package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/agent/codellm"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/bench"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/scheduler"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/worker"
)

// fakeModel answers by problem: `ident` is solved at once, `twice` after one
// test run on wrong code, and `inc` gets 503s forever (an infra error).
func fakeModel(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Role, Content string }
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if r.URL.Path == "/tokenize" {
			_ = json.NewEncoder(w).Encode(map[string]any{"count": 200 * len(req.Messages)})
			return
		}
		user := req.Messages[1].Content
		var text string
		switch {
		case strings.Contains(user, "`ident`"):
			text = "```python\ndef ident(x):\n    return x\n```\n<submit/>"
		case strings.Contains(user, "`twice`") && len(req.Messages) == 2:
			text = "```python\ndef twice(x):\n    return x + x + 1\n```\n<run_tests/>"
		case strings.Contains(user, "`twice`"):
			text = "```python\ndef twice(x):\n    return 2 * x\n```\n<submit/>"
		default:
			http.Error(w, "overloaded", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": text}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 50, "completion_tokens": 10}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestEvalRunEndToEnd(t *testing.T) {
	dsn := os.Getenv("ASI_TEST_DSN")
	if dsn == "" {
		t.Skip("ASI_TEST_DSN not set")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	schema := fmt.Sprintf("eval_%d", time.Now().UnixNano())
	boot, err := store.Open(ctx, dsn, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := boot.Pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	boot.Close()
	sdsn := dsn + "&search_path=" + schema
	s, err := store.Open(ctx, sdsn, 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.Pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		s.Close()
	})
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	// One in-process sandboxd per warm sandbox row, as in production: the
	// agent resets its sandbox before the hidden tests, which would wipe
	// other tasks' working directories if sandboxes shared one daemon.
	if err := s.HeartbeatAgent(ctx, "ag", "test", "p", "n1"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		dir := t.TempDir()
		sbd, err := sandboxd.New(sandboxd.Config{SessionDir: dir + "/work", RunBase: dir + "/runs"})
		if err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		hs := sandboxd.NewHTTPServer(sandboxd.Handler(sbd))
		go func() { _ = hs.Serve(ln) }()
		t.Cleanup(func() { _ = hs.Close() })
		id := fmt.Sprintf("sb-%d", i)
		if err := s.InsertSandbox(ctx, id, "ag", "test", "p", "n1"); err != nil {
			t.Fatal(err)
		}
		if err := s.MarkWarm(ctx, id, "tcp://"+ln.Addr().String(), 0.01); err != nil {
			t.Fatal(err)
		}
	}
	keepAlive := func() {
		for ctx.Err() == nil {
			_ = s.HeartbeatAgent(ctx, "ag", "test", "p", "n1")
			time.Sleep(time.Second)
		}
	}
	go keepAlive()

	model := fakeModel(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	w := worker.New(s, worker.Config{ID: "w1", Node: "n1", Capacity: 8, Poll: 20 * time.Millisecond}, log)
	agent := codellm.New(0, 0, 1)
	agent.BaseBackoff, agent.MaxBackoff = time.Millisecond, 2*time.Millisecond
	w.Agents["code_llm"] = agent
	go func() { _ = w.Run(ctx) }()
	sch := &scheduler.Scheduler{S: s, Log: log, Cfg: scheduler.Config{DSN: sdsn, Tick: 50 * time.Millisecond, Standby: 100 * time.Millisecond}}
	go func() { _ = sch.Run(ctx) }()

	sp, rows, err := LoadSpec(writeSpec(t, func(m map[string]any) {
		m["agent"].(map[string]any)["model"] = map[string]any{"base_url": model.URL + "/v1", "name": "toy", "max_total_tokens": 4096}
		m["retries"] = map[string]any{"infra": 1}
		m["timeouts"] = map[string]any{"task_s": 120, "heartbeat_s": 6}
	}))
	if err != nil {
		t.Fatal(err)
	}
	runID, created, err := Submit(ctx, s, sp, rows)
	if err != nil || !created {
		t.Fatal(err)
	}
	if err := bench.Wait(ctx, s, runID, time.Now().Add(150*time.Second), nil); err != nil {
		t.Fatal(err)
	}
	eps, err := LoadEpisodes(ctx, s, runID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := RunSpec(ctx, s, runID)
	if err != nil || got.Resolved == nil || got.Resolved.Tasks != 9 {
		t.Fatalf("stored spec: %v %+v", err, got)
	}
	r := Compute(runID, eps, 200, 0)
	if r.Tasks != 9 || r.ByState[store.Succeeded] != 6 || r.Errored != 3 || r.Problems != 2 {
		t.Fatalf("states %v errored %d problems %d; errors %v", r.ByState, r.Errored, r.Problems, r.ErrorSamples)
	}
	if r.Pass1.Point != 1 || r.Pass1Greedy == nil || r.Pass1Greedy.Point != 1 || r.PassAtK["2"] != 1 {
		t.Fatalf("pass@1 %+v greedy %+v pass@k %v", r.Pass1, r.Pass1Greedy, r.PassAtK)
	}
	if !strings.Contains(strings.Join(r.ErrorSamples, " "), "giving up after 2 attempts") {
		t.Fatalf("the ERRORED tasks should say why: %v", r.ErrorSamples)
	}
	// the twice episodes ran the tests once and saw the failure report
	for _, e := range eps {
		if e.ProblemID == "p/b" && (e.Output == nil || e.Output.ToolCalls != 1 || e.Output.Turns != 2) {
			t.Fatalf("p/b episode %+v", e.Output)
		}
		if e.Output != nil && (e.Output.PromptTokens == 0 || e.Timings["attempt_s"] <= 0) {
			t.Fatalf("missing accounting: %+v %v", e.Output, e.Timings)
		}
	}
}
