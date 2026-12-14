package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

// testStore connects to ASI_TEST_DSN and isolates the test in a fresh schema.
func testStore(t *testing.T) (*Store, string) {
	t.Helper()
	dsn := os.Getenv("ASI_TEST_DSN")
	if dsn == "" {
		t.Skip("ASI_TEST_DSN not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("t_%d", time.Now().UnixNano())
	boot, err := Open(ctx, dsn, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := boot.Pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	boot.Close()
	sdsn := dsn + "&search_path=" + schema
	s, err := Open(ctx, sdsn, 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.Pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		s.Close()
	})
	return s, sdsn
}

func mkRun(t *testing.T, s *Store, id string, n, retries int, hb float64) {
	t.Helper()
	tasks := make([][]byte, n)
	for i := range tasks {
		tasks[i] = []byte(`{}`)
	}
	if _, _, err := s.CreateRun(context.Background(), RunSpec{ID: id, Tenant: "a", Kind: "bench", Pool: "p",
		InfraRetries: retries, HeartbeatS: hb, TaskTimeoutS: 600, Tasks: tasks}); err != nil {
		t.Fatal(err)
	}
}

func warm(t *testing.T, s *Store, n int) {
	t.Helper()
	ctx := context.Background()
	if err := s.HeartbeatAgent(ctx, "ag", "test", "p", "n1"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("sb-%d-%d", time.Now().UnixNano(), i)
		if err := s.InsertSandbox(ctx, id, "ag", "test", "p", "n1"); err != nil {
			t.Fatal(err)
		}
		if err := s.MarkWarm(ctx, id, "tcp://x", 0.1); err != nil {
			t.Fatal(err)
		}
	}
}

func assignAll(t *testing.T, s *Store, worker string) []Work {
	t.Helper()
	ctx := context.Background()
	st, err := s.LoadSchedState(ctx, 100, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var ds []Decision
	for _, c := range st.Candidates {
		ds = append(ds, Decision{TaskID: c.TaskID, WorkerID: worker, Pool: c.Pool})
	}
	if _, err := s.Assign(ctx, ds); err != nil {
		t.Fatal(err)
	}
	ws, err := s.PollAssigned(ctx, worker)
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func TestIdempotentSubmit(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	spec := RunSpec{ID: "r1", ClientRequestID: "c1", Tenant: "a", Kind: "bench", Pool: "p", Tasks: [][]byte{[]byte(`{}`)}}
	id1, c1, err := s.CreateRun(ctx, spec)
	if err != nil || !c1 {
		t.Fatal(err)
	}
	spec.ID = "r2"
	id2, c2, err := s.CreateRun(ctx, spec)
	if err != nil || c2 || id2 != id1 {
		t.Fatalf("resubmit created a new run: %v %v %v", id2, c2, err)
	}
}

func TestHappyPath(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	mkRun(t, s, "r", 3, 2, 30)
	warm(t, s, 2) // fewer sandboxes than tasks: one task must stay pending
	ws := assignAll(t, s, "w1")
	if len(ws) != 2 {
		t.Fatalf("assigned %d, want 2 (one per warm sandbox)", len(ws))
	}
	for _, w := range ws {
		if err := s.StartAttempt(ctx, w); err != nil {
			t.Fatal(err)
		}
		if err := s.Heartbeat(ctx, w.TaskID, w.Attempt, 30); err != nil {
			t.Fatal(err)
		}
		one := 1.0
		if err := s.Commit(ctx, w.TaskID, w.Attempt, Succeeded, &one, []byte(`{}`), nil); err != nil {
			t.Fatal(err)
		}
	}
	rs, err := s.ResultsAfter(ctx, "r", 0, 10)
	if err != nil || len(rs) != 2 || rs[0].Seq != 1 || rs[1].Seq != 2 {
		t.Fatalf("results %+v %v", rs, err)
	}
	more, _ := s.ResultsAfter(ctx, "r", 1, 10)
	if len(more) != 1 || more[0].Seq != 2 {
		t.Fatalf("cursor: %+v", more)
	}
	st, _ := s.GetRun(ctx, "r")
	if st.ByState[Pending] != 1 || st.ByState[Succeeded] != 2 {
		t.Fatalf("states %v", st.ByState)
	}
}

// The central guarantee: a worker whose lease expired cannot commit after the
// task was reassigned, and the task ends with exactly one result.
func TestFencingAfterLeaseExpiry(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	mkRun(t, s, "r", 1, 3, 0.2) // 200 ms leases
	warm(t, s, 2)
	w1 := assignAll(t, s, "w1")[0]
	if err := s.StartAttempt(ctx, w1); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond) // w1 "pauses" past its lease
	rs, err := s.Reap(ctx, time.Hour, 100)
	if err != nil || rs.LeasesExpired != 1 || rs.Requeued != 1 {
		t.Fatalf("reap %+v %v", rs, err)
	}
	w2 := assignAll(t, s, "w2")[0]
	if w2.Attempt != w1.Attempt+1 {
		t.Fatalf("attempt %d after %d", w2.Attempt, w1.Attempt)
	}
	if err := s.StartAttempt(ctx, w2); err != nil {
		t.Fatal(err)
	}
	// The stale worker wakes up and tries to heartbeat and commit.
	if err := s.Heartbeat(ctx, w1.TaskID, w1.Attempt, 30); !errors.Is(err, ErrFenced) {
		t.Fatalf("stale heartbeat: %v", err)
	}
	if err := s.Commit(ctx, w1.TaskID, w1.Attempt, Succeeded, nil, nil, nil); !errors.Is(err, ErrFenced) {
		t.Fatalf("stale commit: %v", err)
	}
	if err := s.Commit(ctx, w2.TaskID, w2.Attempt, Failed, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	in, _ := s.CheckRun(ctx, "r")
	if in.Results != 1 || in.DuplicateResult != 0 || in.Rejected != 1 || in.NonTerminal != 0 {
		t.Fatalf("integrity %+v", in)
	}
}

func TestInfraRetryBudget(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	mkRun(t, s, "r", 1, 1, 30) // one retry allowed
	warm(t, s, 3)
	w := assignAll(t, s, "w")[0]
	_ = s.StartAttempt(ctx, w)
	if err := s.InfraFail(ctx, w.TaskID, w.Attempt, "boom"); err != nil {
		t.Fatal(err)
	}
	w = assignAll(t, s, "w")[0]
	_ = s.StartAttempt(ctx, w)
	if err := s.InfraFail(ctx, w.TaskID, w.Attempt, "boom again"); err != nil {
		t.Fatal(err)
	}
	st, _ := s.GetRun(ctx, "r")
	if st.ByState[Errored] != 1 {
		t.Fatalf("states %v", st.ByState)
	}
	in, _ := s.CheckRun(ctx, "r")
	if in.Results != 1 || in.NonTerminal != 0 {
		t.Fatalf("integrity %+v", in)
	}
}

func TestDeadSandboxFailsAttempt(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	mkRun(t, s, "r", 1, 3, 30)
	warm(t, s, 2)
	w := assignAll(t, s, "w")[0]
	_ = s.StartAttempt(ctx, w)
	if err := s.MarkDead(ctx, w.SandboxID, "vm exited"); err != nil {
		t.Fatal(err)
	}
	st, _ := s.GetRun(ctx, "r")
	if st.ByState[Pending] != 1 {
		t.Fatalf("task not requeued: %v", st.ByState)
	}
	if err := s.Commit(ctx, w.TaskID, w.Attempt, Succeeded, nil, nil, nil); !errors.Is(err, ErrFenced) {
		t.Fatalf("commit after sandbox death: %v", err)
	}
}

func TestCancel(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	mkRun(t, s, "r", 4, 3, 30)
	warm(t, s, 1)
	w := assignAll(t, s, "w")[0]
	_ = s.StartAttempt(ctx, w)
	if err := s.CancelRun(ctx, "r"); err != nil {
		t.Fatal(err)
	}
	if err := s.Heartbeat(ctx, w.TaskID, w.Attempt, 30); !errors.Is(err, ErrFenced) {
		t.Fatalf("heartbeat after cancel: %v", err)
	}
	in, _ := s.CheckRun(ctx, "r")
	if in.Results != 4 || in.NonTerminal != 0 {
		t.Fatalf("integrity %+v", in)
	}
}

func TestLeaderElection(t *testing.T) {
	_, dsn := testStore(t)
	ctx := context.Background()
	a, err := TryLead(ctx, dsn)
	if err != nil || a == nil {
		t.Fatalf("first leader: %v", err)
	}
	b, err := TryLead(ctx, dsn)
	if err != nil || b != nil {
		t.Fatalf("second leader acquired the lock: %v", err)
	}
	a.Release(ctx)
	c, err := TryLead(ctx, dsn)
	if err != nil || c == nil {
		t.Fatalf("takeover after release: %v", err)
	}
	c.Release(ctx)
}
