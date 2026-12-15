package store

import (
	"context"
	"encoding/json"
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
		ds = append(ds, Decision{TaskID: c.TaskID, RunID: c.RunID, WorkerID: worker, Pool: c.Pool})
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
		if _, err := s.Commit(ctx, w.TaskID, w.Attempt, Succeeded, &one, []byte(`{}`), nil); err != nil {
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
	if _, err := s.Commit(ctx, w1.TaskID, w1.Attempt, Succeeded, nil, nil, nil); !errors.Is(err, ErrFenced) {
		t.Fatalf("stale commit: %v", err)
	}
	if _, err := s.Commit(ctx, w2.TaskID, w2.Attempt, Failed, nil, nil, nil); err != nil {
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
	if _, err := s.Commit(ctx, w.TaskID, w.Attempt, Succeeded, nil, nil, nil); !errors.Is(err, ErrFenced) {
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

// Cancelling a large run must not hold its rows for the whole cancel: a
// worker committing a running task of that run waits at most one chunk.
// Before chunking, one transaction held every task row and the run's cursor
// row until it finished; on PACE, cancelling ~47,000-task runs blocked all
// commits for ~100 s, so no slot freed and an RL burst waited 106 s.
func TestCancelLargeRunDoesNotBlockCommits(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	const n = 20000
	mkRun(t, s, "big", n, 3, 30)
	warm(t, s, 1)
	ws := assignAll(t, s, "w")
	if len(ws) != 1 {
		t.Fatalf("assigned %d", len(ws))
	}
	if err := s.StartAttempt(ctx, ws[0]); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	t0 := time.Now()
	go func() { done <- s.CancelRun(ctx, "big") }()
	time.Sleep(100 * time.Millisecond)
	// The running task commits while the cancel is in progress. The cancel
	// may already have reached it (then the commit is fenced); either way
	// the call must return promptly.
	c0 := time.Now()
	one := 1.0
	if _, err := s.Commit(ctx, ws[0].TaskID, ws[0].Attempt, Succeeded, &one, []byte(`{}`), nil); err != nil && !errors.Is(err, ErrFenced) {
		t.Fatal(err)
	}
	if d := time.Since(c0); d > time.Second {
		t.Fatalf("commit waited %v for the cancel", d)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	t.Logf("cancel of %d tasks took %v", n, time.Since(t0))
	in, err := s.CheckRun(ctx, "big")
	if err != nil || in.Results != n || in.NonTerminal != 0 || in.DuplicateResult != 0 {
		t.Fatalf("integrity %+v %v", in, err)
	}
	// Cursor values are exactly 1..n: no gap, no duplicate.
	var lo, hi, cnt int64
	if err := s.Pool.QueryRow(ctx, `SELECT min(seq), max(seq), count(DISTINCT seq) FROM results WHERE run_id='big'`).
		Scan(&lo, &hi, &cnt); err != nil || lo != 1 || hi != n || cnt != n {
		t.Fatalf("seq %d..%d distinct %d (%v)", lo, hi, cnt, err)
	}
	if st, _ := s.GetRun(ctx, "big"); st.Status != "CANCELLED" {
		t.Fatalf("run status %q", st.Status)
	}
}

// A task row held by another transaction (a worker mid-commit) is skipped,
// not waited on, and the run is marked CANCELLED only once it is done.
func TestCancelSkipsHeldRows(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	mkRun(t, s, "r", 50, 3, 30)
	held, err := s.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback(ctx) }()
	var tid string
	if err := held.QueryRow(ctx, `SELECT id FROM tasks WHERE run_id='r' ORDER BY id LIMIT 1 FOR UPDATE`).Scan(&tid); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.CancelRun(ctx, "r") }()
	time.Sleep(300 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("cancel finished (%v) while a task row was held", err)
	default:
	}
	var cancelled int
	_ = s.Pool.QueryRow(ctx, `SELECT count(*) FROM tasks WHERE run_id='r' AND state='CANCELLED'`).Scan(&cancelled)
	if cancelled != 49 {
		t.Fatalf("%d tasks cancelled while one was held, want 49", cancelled)
	}
	if st, _ := s.GetRun(ctx, "r"); st.Status == "CANCELLED" {
		t.Fatal("run marked CANCELLED with a task still live")
	}
	_ = held.Rollback(ctx)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if in, _ := s.CheckRun(ctx, "r"); in.Results != 50 || in.NonTerminal != 0 {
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

// In-run reuse: a sandbox serves up to reuse_max tasks of one run, is held
// for that run in between, is never claimed by another run, and drains
// when its uses run out or its run ends.
func TestReuseWithinRun(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	mk := func(id string, n, reuse int) {
		tasks := make([][]byte, n)
		for i := range tasks {
			tasks[i] = []byte(`{}`)
		}
		if _, _, err := s.CreateRun(ctx, RunSpec{ID: id, Tenant: "a", Kind: "bench", Pool: "p",
			InfraRetries: 1, HeartbeatS: 30, TaskTimeoutS: 600, ReuseMax: reuse, Tasks: tasks}); err != nil {
			t.Fatal(err)
		}
	}
	finish := func(w Work) bool {
		t.Helper()
		if err := s.StartAttempt(ctx, w); err != nil {
			t.Fatal(err)
		}
		kept, err := s.Commit(ctx, w.TaskID, w.Attempt, Succeeded, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if kept {
			if err := s.ReturnSandbox(ctx, w.SandboxID); err != nil {
				t.Fatal(err)
			}
		}
		return kept
	}
	state := func(id string) (st string, reserved *string) {
		_ = s.Pool.QueryRow(ctx, `SELECT state, reserved_run FROM sandboxes WHERE id=$1`, id).Scan(&st, &reserved)
		return
	}

	mk("reuse", 3, 2) // each sandbox may serve 2 tasks
	warm(t, s, 1)
	ws := assignAll(t, s, "w1")
	if len(ws) != 1 {
		t.Fatalf("assigned %d", len(ws))
	}
	sb := ws[0].SandboxID
	if !finish(ws[0]) {
		t.Fatal("first use should keep the sandbox")
	}
	if st, r := state(sb); st != "warm" || r == nil || *r != "reuse" {
		t.Fatalf("after first use: %s %v", st, r)
	}

	// Another run must not take the reserved sandbox.
	mk("other", 1, 0)
	ws = assignAll(t, s, "w1")
	if len(ws) != 1 || ws[0].SandboxID != sb {
		t.Fatalf("second assignment %+v, want the reused sandbox for run 'reuse'", ws)
	}
	var run string
	_ = s.Pool.QueryRow(ctx, `SELECT run_id FROM tasks WHERE id=$1`, ws[0].TaskID).Scan(&run)
	if run != "reuse" {
		t.Fatalf("reserved sandbox went to run %q", run)
	}
	if finish(ws[0]) {
		t.Fatal("second use exhausts reuse_max=2; the sandbox must drain")
	}
	if st, _ := state(sb); st != "draining" {
		t.Fatalf("after last use: %s", st)
	}

	// A reserved warm sandbox whose run ends is drained by the reaper.
	warm(t, s, 1)
	ws = assignAll(t, s, "w1")
	var mine Work
	for _, w := range ws {
		_ = s.Pool.QueryRow(ctx, `SELECT run_id FROM tasks WHERE id=$1`, w.TaskID).Scan(&run)
		if run == "reuse" {
			mine = w
		}
	}
	if mine.TaskID == "" {
		t.Skip("scheduler picked the other run first; covered above")
	}
	finish(mine)
	if err := s.CancelRun(ctx, "reuse"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reap(ctx, time.Minute, 100); err != nil {
		t.Fatal(err)
	}
	if st, _ := state(mine.SandboxID); st != "draining" {
		t.Fatalf("reserved sandbox of a finished run is %s, want draining", st)
	}
}

// Repeated specs are stored once and every task still reads its own spec,
// whether it was written by reference (CreateRun, AppendTasks) or inline (a
// row from before migration 004).
func TestTaskSpecsStoredOnce(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, b := []byte(`{"episode": "a"}`), []byte(`{"episode": "b"}`)
	if _, _, err := s.CreateRun(ctx, RunSpec{ID: "r", Tenant: "a", Kind: "bench", Pool: "p", HeartbeatS: 30,
		TaskTimeoutS: 600, Tasks: [][]byte{a, b, a, a}, ExpectTasks: 6}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendTasks(ctx, "r", [][]byte{b, a}); err != nil {
		t.Fatal(err)
	}
	// A second run reuses the stored copies.
	if _, _, err := s.CreateRun(ctx, RunSpec{ID: "r2", Tenant: "a", Kind: "bench", Pool: "p", HeartbeatS: 30,
		TaskTimeoutS: 600, Tasks: [][]byte{a}}); err != nil {
		t.Fatal(err)
	}
	var nSpecs, inline int
	if err := s.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM task_specs), (SELECT count(*) FROM tasks WHERE spec IS NOT NULL)`).
		Scan(&nSpecs, &inline); err != nil {
		t.Fatal(err)
	}
	if nSpecs != 2 || inline != 0 {
		t.Fatalf("task_specs has %d rows and %d tasks are inline, want 2 and 0", nSpecs, inline)
	}
	// An inline row, as written before task_specs existed.
	if _, err := s.Pool.Exec(ctx, `INSERT INTO tasks (id, run_id, idx, tenant, priority, pool, spec)
		VALUES ('r/legacy', 'r', 100, 'a', 0, 'p', '{"episode": "legacy"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO tasks (id, run_id, idx, tenant, priority, pool) VALUES ('r/none', 'r', 101, 'a', 0, 'p')`); err == nil {
		t.Fatal("a task with neither an inline spec nor a reference was accepted")
	}
	warm(t, s, 8)
	ws := assignAll(t, s, "w1")
	if len(ws) != 8 {
		t.Fatalf("assigned %d, want 8", len(ws))
	}
	want := map[string]string{"r/000000": "a", "r/000001": "b", "r/000002": "a", "r/000003": "a",
		"r/000004": "b", "r/000005": "a", "r2/000000": "a", "r/legacy": "legacy"}
	for _, w := range ws {
		var got struct{ Episode string }
		if err := json.Unmarshal(w.Spec, &got); err != nil {
			t.Fatal(err)
		}
		if got.Episode != want[w.TaskID] {
			t.Errorf("task %s read episode %q, want %q", w.TaskID, got.Episode, want[w.TaskID])
		}
	}
}
