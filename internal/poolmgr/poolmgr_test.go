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
