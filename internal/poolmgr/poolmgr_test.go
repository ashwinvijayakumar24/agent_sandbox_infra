package poolmgr

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/metrics"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

// fakeBackend creates sandboxes instantly, and can be told to let one vanish.
type fakeBackend struct {
	mu   sync.Mutex
	live map[string]bool
	// listDelay widens the window between reading rows and listing, which
	// is where the original reconciliation race lived.
	listDelay time.Duration
}

func (f *fakeBackend) Name() string { return "fake" }
func (f *fakeBackend) Create(ctx context.Context, id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.live[id] = true
	return "tcp://fake/" + id, nil
}
func (f *fakeBackend) Destroy(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.live, id)
	return nil
}
func (f *fakeBackend) List(ctx context.Context) ([]string, error) {
	f.mu.Lock()
	var ids []string
	for id := range f.live {
		ids = append(ids, id)
	}
	f.mu.Unlock()
	// The snapshot is taken; anything created from here on is missing from
	// it, as with a slow "docker ps".
	time.Sleep(f.listDelay)
	return ids, nil
}

func openStore(t *testing.T) *store.Store {
	dsn := os.Getenv("ASI_TEST_DSN")
	if dsn == "" {
		t.Skip("ASI_TEST_DSN not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("pm_%d", time.Now().UnixNano())
	boot, err := store.Open(ctx, dsn, 2)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = boot.Pool.Exec(ctx, "CREATE SCHEMA "+schema)
	boot.Close()
	s, err := store.Open(ctx, dsn+"&search_path="+schema, 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.Pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); s.Close() })
	return s
}

// Sandboxes created while reconciliation is listing must not be declared
// vanished or orphaned; a sandbox that really disappears must be.
func TestReconcileNoFalseVanish(t *testing.T) {
	s := openStore(t)
	fb := &fakeBackend{live: map[string]bool{}, listDelay: 50 * time.Millisecond}
	// The counter is process-wide: measure changes from here (go test -count=N).
	base := testutil.ToFloat64(metrics.SandboxVanished.WithLabelValues("fake"))
	m := New(s, fb, Config{AgentID: "ag", Pool: "p", Node: "n", Target: 10, MaxCreating: 10,
		Interval: 5 * time.Millisecond, Reconcile: 10 * time.Millisecond}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = m.Run(ctx); close(done) }()
	// Keep claiming-and-draining so the pool constantly creates new sandboxes.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, _ = s.Pool.Exec(ctx, `UPDATE sandboxes SET state='draining' WHERE id IN (SELECT id FROM sandboxes WHERE state='warm' LIMIT 2)`)
		time.Sleep(20 * time.Millisecond)
	}
	churnVanished := testutil.ToFloat64(metrics.SandboxVanished.WithLabelValues("fake")) - base
	// Now make one warm sandbox really vanish.
	var victim string
	_ = s.Pool.QueryRow(ctx, `SELECT id FROM sandboxes WHERE state='warm' LIMIT 1`).Scan(&victim)
	_ = fb.Destroy(ctx, victim)
	// Wait for reconciliation to notice, with room for slow CI machines (a
	// fixed 300 ms sleep failed there).
	var st string
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		_ = s.Pool.QueryRow(ctx, `SELECT state FROM sandboxes WHERE id=$1`, victim).Scan(&st)
		if st == "dead" {
			break
		}
	}
	cancel()
	<-done
	if st != "dead" {
		t.Fatalf("really vanished sandbox is %q, want dead", st)
	}
	if churnVanished != 0 {
		t.Fatalf("%v healthy sandboxes were declared vanished during churn", churnVanished)
	}
	if got := testutil.ToFloat64(metrics.SandboxVanished.WithLabelValues("fake")) - base; got != 1 {
		t.Fatalf("vanished counter %v after one real loss, want 1", got)
	}
}

func TestReuseKeyReservationsCountTowardTarget(t *testing.T) {
	s := openStore(t)
	fb := &fakeBackend{live: map[string]bool{}}
	m := New(s, fb, Config{AgentID: "ag", Pool: "p", Node: "n", Target: 4, MaxCreating: 4,
		Interval: 5 * time.Millisecond, Reconcile: time.Hour}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	count := func(q string) (n int) {
		_ = s.Pool.QueryRow(ctx, q).Scan(&n)
		return
	}
	waitFor := func(what string, ok func() bool) {
		for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	waitFor("4 warm", func() bool { return count(`SELECT count(*) FROM sandboxes WHERE state='warm'`) == 4 })
	// A RunOnce reuse key holds every warm sandbox. Reservations by a key
	// grow with the key's client concurrency, so they must not make the pool
	// grow too: no new sandbox may be created.
	_, _ = s.Pool.Exec(ctx, `UPDATE sandboxes SET reserved_run='rk:t/k', reserved_until=now() + interval '1 hour' WHERE state='warm'`)
	time.Sleep(200 * time.Millisecond)
	if n := count(`SELECT count(*) FROM sandboxes WHERE state <> 'dead'`); n != 4 {
		t.Fatalf("pool grew to %d sandboxes with all 4 held by a reuse key; want 4", n)
	}
	// A run's in-run reservations, by contrast, do not count: the pool tops up.
	_, _ = s.Pool.Exec(ctx, `UPDATE sandboxes SET reserved_run='run-1' WHERE id IN (SELECT id FROM sandboxes WHERE state='warm' LIMIT 2)`)
	waitFor("2 replacements", func() bool { return count(`SELECT count(*) FROM sandboxes WHERE state <> 'dead'`) == 6 })
}

func TestMaxTotalCapsSandboxesInUse(t *testing.T) {
	s := openStore(t)
	fb := &fakeBackend{live: map[string]bool{}}
	m := New(s, fb, Config{AgentID: "ag", Pool: "p", Node: "n", Target: 2, MaxCreating: 4, MaxTotal: 3,
		Interval: 5 * time.Millisecond, Reconcile: time.Hour}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	count := func(q string) (n int) {
		_ = s.Pool.QueryRow(ctx, q).Scan(&n)
		return
	}
	// Keep claiming every warm sandbox, as many RunOnce clients would. The
	// target counts only idle sandboxes, so without the cap the pool would
	// keep creating; with it, it stops at 3.
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		_, _ = s.Pool.Exec(ctx, `UPDATE sandboxes SET state='claimed' WHERE state='warm'`)
		if n := count(`SELECT count(*) FROM sandboxes WHERE state IN ('creating','warm','claimed','resetting')`); n > 3 {
			t.Fatalf("%d live sandboxes with MaxTotal 3", n)
		}
	}
	if n := count(`SELECT count(*) FROM sandboxes WHERE state='claimed'`); n != 3 {
		t.Fatalf("%d claimed, want the pool to fill up to its cap of 3", n)
	}
}

// A control loop stuck in a slow backend call must not stop the heartbeat:
// the agent is alive, and missing heartbeats would get its healthy
// sandboxes declared dead (scale session 17177738).
func TestHeartbeatSurvivesSlowBackend(t *testing.T) {
	s := openStore(t)
	fb := &fakeBackend{live: map[string]bool{}, listDelay: 2 * time.Second}
	m := New(s, fb, Config{AgentID: "ag", Pool: "p", Node: "n", Target: 2, MaxCreating: 2,
		Interval: 5 * time.Millisecond, Reconcile: 10 * time.Millisecond, HeartbeatEvery: 50 * time.Millisecond},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	// Reconcile starts after 10 ms and then blocks in List for 2 s. Sample
	// the heartbeat age during that window.
	time.Sleep(300 * time.Millisecond)
	var worst time.Duration
	for end := time.Now().Add(1200 * time.Millisecond); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		var age float64
		if err := s.Pool.QueryRow(context.Background(),
			`SELECT extract(epoch FROM now() - heartbeat_at) FROM agents WHERE id='ag'`).Scan(&age); err != nil {
			t.Fatal(err)
		}
		if d := time.Duration(age * float64(time.Second)); d > worst {
			worst = d
		}
	}
	if worst > 500*time.Millisecond {
		t.Fatalf("heartbeat went %v stale while the backend was slow; want under 500 ms", worst)
	}
}
