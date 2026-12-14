package codellm

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/agent/codeenv"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
)

// fakeLLM is a scripted OpenAI-compatible server. Each chat request gets
// the next reply; every request body is kept for checks.
type fakeLLM struct {
	mu       sync.Mutex
	replies  []reply
	requests []map[string]any
	tokenize []int // counts /tokenize returns in turn (the last repeats); empty means 404
	fail5xx  int   // fail this many chat requests with 503 first
	srv      *httptest.Server
}

type reply struct {
	text       string
	stopReason any
	finish     string
}

func newFake(t *testing.T, replies ...reply) *fakeLLM {
	f := &fakeLLM{replies: replies}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/tokenize":
			if len(f.tokenize) == 0 {
				http.NotFound(w, r)
				return
			}
			n := f.tokenize[0]
			if len(f.tokenize) > 1 {
				f.tokenize = f.tokenize[1:]
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"count": n})
		case "/v1/chat/completions":
			if f.fail5xx > 0 {
				f.fail5xx--
				http.Error(w, "overloaded", http.StatusServiceUnavailable)
				return
			}
			f.requests = append(f.requests, body)
			if len(f.replies) == 0 {
				http.Error(w, "script exhausted", http.StatusInternalServerError)
				return
			}
			rp := f.replies[0]
			f.replies = f.replies[1:]
			fin := rp.finish
			if fin == "" {
				fin = "stop"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": rp.text},
					"finish_reason": fin, "stop_reason": rp.stopReason}},
				"usage": map[string]any{"prompt_tokens": 100 * len(f.requests), "completion_tokens": 20},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// startSandboxd runs an in-process sandboxd on TCP, as internal/api's tests do.
func startSandboxd(t *testing.T) *sandboxd.Runner {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not found")
	}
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
	r, err := sandboxd.NewRunner("tcp://" + ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

const problemRow = `{"id": "toy/double", "statement": "Return twice x.\n", "entry_point": "double",
 "public_tests": ["assert double(1) == 2", "assert double(2)==4"],
 "hidden_tests": ["assert double(0) == 0", {"call": "double(-3)", "expected": "-6"}, "assert double(10) == 20"],
 "reference_solution": "def double(x): return 2*x", "source": "toy"}`

func spec(t *testing.T, base string, extra map[string]any) json.RawMessage {
	t.Helper()
	var prob map[string]any
	if err := json.Unmarshal([]byte(problemRow), &prob); err != nil {
		t.Fatal(err)
	}
	s := map[string]any{"agent": "code_llm", "problem": prob, "split": "eval_id", "problem_index": 7, "sample": 2,
		"group_seed": 7, "per_test_s": 4.0,
		"model": map[string]any{"base_url": base + "/v1", "name": "llama", "max_tokens_per_turn": 768, "max_total_tokens": 4096}}
	for k, v := range extra {
		s[k] = v
	}
	b, _ := json.Marshal(s)
	return b
}

func fastAgent() *Agent {
	a := New(0, 0, 3)
	a.BaseBackoff, a.MaxBackoff = time.Millisecond, 5*time.Millisecond
	return a
}

const (
	wrong = "Let me try.\n```python\ndef double(x):\n    return x + 1\n```\n"
	right = "Fixed.\n```python\ndef double(x):\n    return 2 * x\n```\n"
)

func TestEndToEndRunTestsThenSubmit(t *testing.T) {
	sb := startSandboxd(t)
	// turn 1 runs the tests on wrong code; the server drops the tag but
	// reports it in stop_reason. Turn 2 fixes the code and submits.
	f := newFake(t, reply{text: wrong, stopReason: codeenv.RunTag}, reply{text: right + codeenv.SubmitTag, stopReason: codeenv.SubmitTag})
	f.tokenize = []int{300}
	f.fail5xx = 2 // the first call is retried twice
	out, err := fastAgent().Run(context.Background(), spec(t, f.srv.URL, nil), sb)
	if err != nil {
		t.Fatal(err)
	}
	o := out.Output.(Output)
	if !out.Passed || *out.Score != 1.0 || o.Reward != 1 || !o.HiddenPassed || o.HiddenFrac != 1 || !o.PublicPassed ||
		o.NInvalid != 0 || o.ToolCalls != 1 || o.Turns != 2 || o.FinishReason != "submit" || !o.ValidProtocol {
		t.Fatalf("outcome %+v", o)
	}
	if o.Reset != "sandboxd_reset" || o.ContextCheck != "tokenize" || o.ModelCallAttempts != 4 {
		t.Fatalf("reset %q context %q attempts %d", o.Reset, o.ContextCheck, o.ModelCallAttempts)
	}
	if o.PromptTokens != 300 || o.CompletionTokens != 40 || len(o.TurnLog) != 2 || !o.TurnLog[0].TagReappended {
		t.Fatalf("tokens %d/%d log %+v", o.PromptTokens, o.CompletionTokens, o.TurnLog)
	}
	// the transcript: system, user, the first reply with its tag put back,
	// the test report, the final reply
	tr := o.Transcript
	if len(tr) != 5 || tr[2].Content != wrong+codeenv.RunTag || tr[4].Content != right+codeenv.SubmitTag {
		t.Fatalf("transcript %q", tr)
	}
	want := "1/2 public tests passed.\nPASS: assert double(1) == 2\nFAIL: assert double(2) == 4\n  got 3"
	if tr[3].Content != want {
		t.Fatalf("feedback %q want %q", tr[3].Content, want)
	}
	if tr[1].Content != "Return twice x.\n\nYour function must be named `double`.\n\nPublic tests:\n```python\nassert double(1) == 2\nassert double(2) == 4\n```" {
		t.Fatalf("prompt %q", tr[1].Content)
	}
	// what the server was asked: the RL repo's stop tags, seeds and budget
	ep := codeenv.EpisodeSeed(7, 2)
	for i, req := range f.requests {
		if req["max_tokens"] != 768.0 || req["temperature"] != 1.0 || req["top_p"] != 1.0 ||
			req["include_stop_str_in_output"] != true {
			t.Fatalf("request %d: %v", i, req)
		}
		if req["seed"] != float64(codeenv.TurnSeed(ep, i)) { // JSON numbers decode as float64
			t.Fatalf("request %d seed %v want %d", i, req["seed"], codeenv.TurnSeed(ep, i))
		}
		stop := req["stop"].([]any)
		if stop[0] != codeenv.RunTag || stop[1] != codeenv.SubmitTag {
			t.Fatalf("stop %v", stop)
		}
	}
	if msgs := f.requests[1]["messages"].([]any); len(msgs) != 4 {
		t.Fatalf("second request has %d messages", len(msgs))
	}
}

func TestWrongAnswerIsAFailureNotAnError(t *testing.T) {
	sb := startSandboxd(t)
	f := newFake(t, reply{text: "no tag here"}, reply{text: wrong + codeenv.SubmitTag, stopReason: codeenv.SubmitTag})
	out, err := fastAgent().Run(context.Background(), spec(t, f.srv.URL, map[string]any{"max_tool_calls": 0, "max_turns": 2}), sb)
	if err != nil {
		t.Fatal(err)
	}
	o := out.Output.(Output)
	if out.Passed || o.Reward != -0.1 || o.NInvalid != 1 || o.HiddenFrac != 0 /* stop_on=fail stops at the first failure */ || o.ValidProtocol || o.ContextCheck != "estimate" {
		t.Fatalf("outcome %+v", o)
	}
	if !strings.HasPrefix(o.Transcript[0].Content, "You are solving a Python programming problem.\nWrite your complete") {
		t.Fatalf("single-turn system prompt expected, got %q", o.Transcript[0].Content)
	}
}

func TestContextLimitEndsTheEpisode(t *testing.T) {
	sb := startSandboxd(t)
	f := newFake(t, reply{text: wrong + codeenv.RunTag, stopReason: codeenv.RunTag})
	// the prompt leaves 196 tokens for the first turn; after the test report
	// the conversation fills the context, so the episode ends there
	f.tokenize = []int{3900, 4096}
	out, err := fastAgent().Run(context.Background(), spec(t, f.srv.URL, nil), sb)
	if err != nil {
		t.Fatal(err)
	}
	o := out.Output.(Output)
	if o.FinishReason != "context_limit" {
		t.Fatalf("finish %q", o.FinishReason)
	}
	if f.requests[0]["max_tokens"] != 196.0 || o.Turns != 1 || o.Submitted || o.Reward != 0 {
		t.Fatalf("budget %v outcome %+v", f.requests[0]["max_tokens"], o)
	}
	if o.ToolCalls != 1 || len(o.Transcript) != 4 {
		t.Fatalf("the test run and its report must be kept: %+v", o)
	}
}

func TestGatewayFailureIsAnInfraError(t *testing.T) {
	sb := startSandboxd(t)
	f := newFake(t)
	f.fail5xx = 100
	_, err := fastAgent().Run(context.Background(), spec(t, f.srv.URL, nil), sb)
	if err == nil || !strings.Contains(err.Error(), "giving up after 4 attempts") {
		t.Fatalf("want an infra error, got %v", err)
	}
}

func TestCapTranscript(t *testing.T) {
	ms := []codeenv.Message{{Role: "system", Content: "aaaa"}, {Role: "user", Content: "bébé"}, {Role: "assistant", Content: "c"}}
	got, cut := capTranscript(ms, 6)
	if !cut || len(got) != 2 || got[1].Content != "b\n...[transcript truncated]" {
		t.Fatalf("%q %v", got, cut)
	}
	got, cut = capTranscript(ms, 100)
	if cut || len(got) != 3 {
		t.Fatalf("%q %v", got, cut)
	}
}
