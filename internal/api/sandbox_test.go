package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	sandboxv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandbox/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandbox/v1/sandboxv1connect"
	sandboxdv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

// sandboxSetup starts one in-process sandboxd and registers n warm sandbox
// rows pointing at it.
func sandboxSetup(t *testing.T, n int) (*store.Store, sandboxv1connect.SandboxServiceClient) {
	s, _ := setup(t)
	dir := t.TempDir()
	srv, err := sandboxd.New(sandboxd.Config{SessionDir: dir + "/work", RunBase: dir + "/runs"})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := sandboxd.NewHTTPServer(sandboxd.Handler(srv))
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() { _ = hs.Close() })
	ctx := context.Background()
	if err := s.HeartbeatAgent(ctx, "ag", "test", "default", "n1"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("sb-%d", i)
		if err := s.InsertSandbox(ctx, id, "ag", "test", "default", "n1"); err != nil {
			t.Fatal(err)
		}
		if err := s.MarkWarm(ctx, id, "tcp://"+ln.Addr().String(), 0.01); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	path, h := sandboxv1connect.NewSandboxServiceHandler(&SandboxServer{S: s, ReuseIdle: time.Minute})
	mux.Handle(path, h)
	api := httptest.NewServer(mux)
	t.Cleanup(api.Close)
	return s, sandboxv1connect.NewSandboxServiceClient(api.Client(), api.URL)
}

func state(t *testing.T, s *store.Store, id string) (st string, reserved *string) {
	t.Helper()
	_ = s.Pool.QueryRow(context.Background(), `SELECT state, reserved_run FROM sandboxes WHERE id=$1`, id).Scan(&st, &reserved)
	return
}

func runReq(key string) *sandboxv1.RunOnceRequest {
	in := "hi"
	return &sandboxv1.RunOnceRequest{Tenant: "t", ReuseKey: key, ReuseMax: 3, ClaimTimeoutS: 1, Run: &sandboxdv1.RunRequest{
		Files: map[string]string{"a.txt": "file"}, Cmd: []string{"/bin/sh", "-c", "cat a.txt; cat"}, Stdin: &in,
		Limits: &sandboxdv1.Limits{WallS: 5}}}
}

func TestRunOnce(t *testing.T) {
	s, c := sandboxSetup(t, 1)
	ctx := context.Background()
	res, err := c.RunOnce(ctx, connect.NewRequest(runReq("")))
	if err != nil || string(res.Msg.Result.Stdout) != "filehi" || res.Msg.Result.GetExitCode() != 0 {
		t.Fatalf("run once: %v %+v", err, res)
	}
	if st, _ := state(t, s, res.Msg.SandboxId); st != "draining" {
		t.Fatalf("without reuse the sandbox must drain, got %s", st)
	}
	// The only sandbox is draining: the next call times out cleanly.
	_, err = c.RunOnce(ctx, connect.NewRequest(runReq("")))
	if connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("no warm sandbox: %v", err)
	}
}

func TestRunOnceReuseKey(t *testing.T) {
	s, c := sandboxSetup(t, 2)
	ctx := context.Background()
	first, err := c.RunOnce(ctx, connect.NewRequest(runReq("trainer-1")))
	if err != nil {
		t.Fatal(err)
	}
	sb := first.Msg.SandboxId
	if st, r := state(t, s, sb); st != "warm" || r == nil || *r != "rk:t/trainer-1" {
		t.Fatalf("after a reuse-key call: %s %v", st, r)
	}
	// A call with another key (or none) must not take the reserved sandbox.
	other, err := c.RunOnce(ctx, connect.NewRequest(runReq("")))
	if err != nil || other.Msg.SandboxId == sb {
		t.Fatalf("another caller got the reserved sandbox: %v %v", err, other)
	}
	// The same key gets it back, up to reuse_max = 3 uses in total.
	for i := 2; i <= 3; i++ {
		again, err := c.RunOnce(ctx, connect.NewRequest(runReq("trainer-1")))
		if err != nil || again.Msg.SandboxId != sb {
			t.Fatalf("use %d: %v %v", i, err, again)
		}
	}
	if st, _ := state(t, s, sb); st != "draining" {
		t.Fatalf("after reuse_max uses the sandbox must drain, got %s", st)
	}
}

func TestSessionsAndExpiry(t *testing.T) {
	s, c := sandboxSetup(t, 1)
	ctx := context.Background()
	cs, err := c.CreateSession(ctx, connect.NewRequest(&sandboxv1.CreateSessionRequest{Tenant: "t", TtlS: 1}))
	if err != nil {
		t.Fatal(err)
	}
	id := cs.Msg.SessionId
	if _, err := c.WriteFiles(ctx, connect.NewRequest(&sandboxv1.WriteFilesRequest{SessionId: id, Files: map[string][]byte{"x.txt": []byte("42")}})); err != nil {
		t.Fatal(err)
	}
	ex, err := c.Exec(ctx, connect.NewRequest(&sandboxv1.ExecRequest{SessionId: id, Exec: &sandboxdv1.ExecRequest{Cmd: []string{"cat", "x.txt"}}}))
	if err != nil || string(ex.Msg.Result.Stdout) != "42" {
		t.Fatalf("exec: %v %+v", err, ex)
	}
	rd, err := c.ReadFile(ctx, connect.NewRequest(&sandboxv1.ReadFileRequest{SessionId: id, Path: "x.txt"}))
	if err != nil || string(rd.Msg.Content) != "42" {
		t.Fatalf("read: %v", err)
	}
	// Let the session expire; the reaper drains its sandbox and later calls fail.
	time.Sleep(1200 * time.Millisecond)
	rs, err := s.Reap(ctx, time.Minute, 100)
	if err != nil || rs.ExpiredSessions != 1 {
		t.Fatalf("reap: %+v %v", rs, err)
	}
	if st, _ := state(t, s, cs.Msg.SandboxId); st != "draining" {
		t.Fatalf("expired session's sandbox is %s", st)
	}
	_, err = c.Exec(ctx, connect.NewRequest(&sandboxv1.ExecRequest{SessionId: id, Exec: &sandboxdv1.ExecRequest{Cmd: []string{"true"}}}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("call on an expired session: %v", err)
	}
}

func TestRunOnceServesInArrivalOrder(t *testing.T) {
	_, c := sandboxSetup(t, 1)
	ctx := context.Background()
	const n = 6
	order := make(chan int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := &sandboxv1.RunOnceRequest{Tenant: "t", ReuseKey: "fifo", ReuseMax: 100, ClaimTimeoutS: 20,
				Run: &sandboxdv1.RunRequest{Cmd: []string{"/bin/sh", "-c", "sleep 0.15"}, Limits: &sandboxdv1.Limits{WallS: 5}}}
			if _, err := c.RunOnce(ctx, connect.NewRequest(req)); err != nil {
				t.Error(err)
				return
			}
			order <- i
		}(i)
		time.Sleep(30 * time.Millisecond) // arrivals well apart, all while the sandbox is busy
	}
	wg.Wait()
	close(order)
	want := 0
	for got := range order {
		if got != want {
			t.Fatalf("served out of arrival order: got %d, want %d", got, want)
		}
		want++
	}
}

func TestReuseKeysAreScopedByTenant(t *testing.T) {
	s, c := sandboxSetup(t, 2)
	ctx := context.Background()
	a, err := c.RunOnce(ctx, connect.NewRequest(runReq("shared")))
	if err != nil {
		t.Fatal(err)
	}
	// Another tenant that picks the same key string must get a different sandbox.
	req := runReq("shared")
	req.Tenant = "other"
	b, err := c.RunOnce(ctx, connect.NewRequest(req))
	if err != nil {
		t.Fatal(err)
	}
	if b.Msg.SandboxId == a.Msg.SandboxId {
		t.Fatal("two tenants shared a sandbox through the same reuse key")
	}
	if _, r := state(t, s, b.Msg.SandboxId); r == nil || *r != "rk:other/shared" {
		t.Fatalf("reservation %v, want rk:other/shared", r)
	}
}

func TestReuseEvictsAnotherKeysIdleReservation(t *testing.T) {
	s, c := sandboxSetup(t, 1)
	ctx := context.Background()
	a, err := c.RunOnce(ctx, connect.NewRequest(runReq("a")))
	if err != nil {
		t.Fatal(err)
	}
	held := a.Msg.SandboxId // the only sandbox, now reserved for key a
	// A caller with key b finds nothing free: it must evict a's idle
	// reservation (never use it), and get the replacement the pool makes.
	done := make(chan error, 1)
	go func() {
		req := runReq("b")
		req.ClaimTimeoutS = 10
		res, err := c.RunOnce(ctx, connect.NewRequest(req))
		if err == nil && res.Msg.SandboxId == held {
			err = errors.New("key b was handed key a's sandbox")
		}
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if st, _ := state(t, s, held); st == "draining" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("key a's idle reservation was not evicted")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Stand in for the pool manager: replace the drained sandbox.
	var ep string
	_ = s.Pool.QueryRow(ctx, `SELECT endpoint FROM sandboxes WHERE id=$1`, held).Scan(&ep)
	if err := s.InsertSandbox(ctx, "sb-new", "ag", "test", "default", "n1"); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkWarm(ctx, "sb-new", ep, 0.01); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
