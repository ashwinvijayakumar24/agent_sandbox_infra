// Package codellm is the code_llm agent: it runs one episode of the RL
// repo's multi-turn coding task (internal/agent/codeenv) with a real model
// behind an OpenAI-compatible chat-completions endpoint, and grades the
// submitted code on the hidden tests in a reset sandbox.
//
// The loop mirrors pts.rollout.agentic.run_code_episode turn for turn: the
// same stop tags, per-turn token budget, context cap, per-turn seeds and
// end reasons. The one structural difference is that the RL repo sends
// token ids and asi sends chat messages; docs/eval_mode.md explains why
// that keeps the task the same.
package codellm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	sandboxdv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/agent/codeenv"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/agent/llm"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/worker"
)

// ModelSpec says which model to call and how to sample.
type ModelSpec struct {
	BaseURL          string   `json:"base_url"`
	Name             string   `json:"name"`
	Temperature      *float64 `json:"temperature,omitempty"` // default 1.0
	TopP             *float64 `json:"top_p,omitempty"`       // default 1.0
	MaxTokensPerTurn int      `json:"max_tokens_per_turn"`   // default 768
	// MaxTotalTokens caps prompt plus completion (the RL repo's
	// max_total_tokens, normally the server's max_model_len). 0 means no cap.
	MaxTotalTokens int `json:"max_total_tokens"`
	// TokenizeURL is vLLM's /tokenize endpoint, used to count the next
	// prompt exactly. Empty means derive it from BaseURL ("/v1" replaced by
	// "/tokenize"); "off" means estimate instead.
	TokenizeURL string `json:"tokenize_url,omitempty"`
	// APIKeyEnv names the worker environment variable that holds the API
	// key. The key itself never goes in a spec.
	APIKeyEnv string `json:"api_key_env,omitempty"`
	// VLLM enables vLLM's request and response extensions (default true).
	VLLM *bool `json:"vllm,omitempty"`
}

// Spec is the code_llm task spec.
type Spec struct {
	Agent   string             `json:"agent"`
	Problem codeenv.RawProblem `json:"problem"` // a row of the RL repo's data/code/*.jsonl
	Split   string             `json:"split,omitempty"`
	// ProblemIndex is the row's position in its split and Sample the
	// episode's index among the problem's samples; with GroupSeed they
	// identify the episode exactly as the RL repo's eval does.
	ProblemIndex int    `json:"problem_index"`
	Kind         string `json:"kind,omitempty"` // "sampled" or "greedy"
	Sample       int    `json:"sample"`
	// GroupSeed is the RL repo's group seed for this problem; nil sends no
	// seeds (sampling is then not reproducible).
	GroupSeed    *int64    `json:"group_seed,omitempty"`
	Model        ModelSpec `json:"model"`
	MaxToolCalls *int      `json:"max_tool_calls,omitempty"` // default 3
	MaxTurns     int       `json:"max_turns,omitempty"`      // default max_tool_calls + 2
	PerTestS     float64   `json:"per_test_s,omitempty"`     // default 4.0
	Python       string    `json:"python,omitempty"`         // interpreter in the sandbox, default python3
	// TranscriptMaxChars caps the transcript kept in the output (default 32000).
	TranscriptMaxChars int `json:"transcript_max_chars,omitempty"`
}

// Agent runs code_llm tasks. One Agent serves every task in a worker
// process, so its Limiter is shared by all of them.
type Agent struct {
	HTTP       *http.Client
	Limiter    *llm.Limiter
	MaxRetries int
	// BaseBackoff and MaxBackoff tune the retry delays (defaults 0.5 s, 30 s).
	BaseBackoff, MaxBackoff time.Duration
	Getenv                  func(string) string
}

// New returns an agent with a limiter of rps requests and tps tokens per
// second (0 = unlimited) and the given retry budget per request.
func New(rps, tps float64, maxRetries int) *Agent {
	return &Agent{HTTP: &http.Client{Transport: http.DefaultTransport}, Limiter: llm.NewLimiter(rps, tps),
		MaxRetries: maxRetries, Getenv: os.Getenv}
}

// TurnRecord is what one model call cost.
type TurnRecord struct {
	llm.Response
	MaxTokens int    `json:"max_tokens"`
	Seed      *int64 `json:"seed,omitempty"`
	Action    string `json:"action"`
}

// Output is the task's committed output.
type Output struct {
	ProblemID         string             `json:"problem_id"`
	Split             string             `json:"split,omitempty"`
	ProblemIndex      int                `json:"problem_index"`
	Kind              string             `json:"kind"`
	Sample            int                `json:"sample"`
	Reward            float64            `json:"reward"`
	HiddenPassed      bool               `json:"hidden_passed"`
	HiddenFrac        float64            `json:"hidden_frac"`
	PublicPassed      bool               `json:"public_passed"`
	Submitted         bool               `json:"submitted"`
	ValidProtocol     bool               `json:"valid_protocol"`
	NInvalid          int                `json:"n_invalid"`
	ToolCalls         int                `json:"tool_calls"`
	Turns             int                `json:"turns"`
	FinishReason      string             `json:"finish_reason"` // submit | max_turns | context_limit
	TurnFinish        []string           `json:"turn_finish_reasons"`
	PromptTokens      int                `json:"prompt_tokens"`
	CompletionTokens  int                `json:"completion_tokens"`
	TurnLog           []TurnRecord       `json:"turn_log"`
	ModelS            float64            `json:"model_s"`
	ToolWaitS         float64            `json:"tool_wait_s"`
	HiddenS           float64            `json:"hidden_s"`
	SandboxExecS      float64            `json:"sandbox_exec_s"` // sandbox time of every grading call
	Reset             string             `json:"reset"`          // how the sandbox was reset before hidden grading
	ContextCheck      string             `json:"context_check"`  // tokenize | estimate | off
	EpisodeSeed       *int64             `json:"episode_seed,omitempty"`
	HiddenReason      string             `json:"hidden_reason,omitempty"`
	AuditEvents       []string           `json:"audit_events"`
	FinalCode         *string            `json:"final_code"`
	Transcript        []codeenv.Message  `json:"transcript"`
	TranscriptCut     bool               `json:"transcript_truncated,omitempty"`
	NMessages         int                `json:"n_messages"`
	Temperature       float64            `json:"temperature"`
	Settings          map[string]float64 `json:"settings"`
	RateLimiterWaitS  float64            `json:"rate_limiter_wait_s"`
	ModelCallAttempts int                `json:"model_call_attempts"`
}

func (s *Spec) defaults() error {
	if s.Model.BaseURL == "" || s.Model.Name == "" {
		return errors.New("code_llm: model.base_url and model.name are required")
	}
	if s.Model.MaxTokensPerTurn <= 0 {
		s.Model.MaxTokensPerTurn = 768
	}
	if s.Model.Temperature == nil {
		one := 1.0
		s.Model.Temperature = &one
	}
	if s.Model.TopP == nil {
		one := 1.0
		s.Model.TopP = &one
	}
	if s.MaxToolCalls == nil {
		three := 3
		s.MaxToolCalls = &three
	}
	if s.MaxTurns <= 0 {
		s.MaxTurns = *s.MaxToolCalls + 2
	}
	if s.PerTestS <= 0 {
		s.PerTestS = codeenv.DefaultPerTestS
	}
	if s.Python == "" {
		s.Python = "python3"
	}
	if s.TranscriptMaxChars <= 0 {
		s.TranscriptMaxChars = 32000
	}
	if s.Kind == "" {
		s.Kind = "sampled"
	}
	return nil
}

func toLLM(ms []codeenv.Message) []llm.Message {
	out := make([]llm.Message, len(ms))
	for i, m := range ms {
		out[i] = llm.Message{Role: m.Role, Content: m.Content}
	}
	return out
}

// tokenizeURL derives vLLM's /tokenize from a .../v1 base URL.
func tokenizeURL(m ModelSpec) string {
	if m.TokenizeURL != "" {
		return m.TokenizeURL
	}
	b := strings.TrimRight(m.BaseURL, "/")
	return strings.TrimSuffix(b, "/v1") + "/tokenize"
}

// Resetter is a sandbox that can wipe itself (kill stray processes, empty
// its directories) between uses.
type Resetter interface {
	Reset(ctx context.Context) error
}

// resetFunc returns how to reset sb before the hidden tests, or nil.
func resetFunc(sb sandbox.Runner) (func(context.Context) error, string) {
	switch r := sb.(type) {
	case Resetter:
		return r.Reset, "reset"
	case *sandboxd.Runner:
		return func(ctx context.Context) error {
			_, err := r.C.Reset(ctx, connect.NewRequest(&sandboxdv1.ResetRequest{}))
			return err
		}, "sandboxd_reset"
	}
	return nil, "none"
}

// Run implements worker.Agent.
func (a *Agent) Run(ctx context.Context, raw json.RawMessage, sb sandbox.Runner) (worker.Outcome, error) {
	var sp Spec
	if err := json.Unmarshal(raw, &sp); err != nil {
		return worker.Outcome{}, fmt.Errorf("code_llm spec: %w", err)
	}
	if err := sp.defaults(); err != nil {
		return worker.Outcome{}, err
	}
	prob, err := codeenv.LoadProblem(ctx, sb, sp.Python, sp.Problem)
	if err != nil {
		return worker.Outcome{}, fmt.Errorf("loading problem %s: %w", sp.Problem.ID, err)
	}
	getenv := a.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	key := ""
	if sp.Model.APIKeyEnv != "" {
		key = getenv(sp.Model.APIKeyEnv)
	}
	vllm := sp.Model.VLLM == nil || *sp.Model.VLLM
	client := llm.New(llm.Config{BaseURL: sp.Model.BaseURL, Model: sp.Model.Name, APIKey: key, VLLM: vllm,
		MaxRetries: a.MaxRetries, BaseBackoff: a.BaseBackoff, MaxBackoff: a.MaxBackoff}, a.HTTP, a.Limiter)

	tim := &timing{Runner: sb}
	grader := codeenv.Grader{Runner: tim, Python: sp.Python}
	ep := codeenv.NewEpisode(prob, grader, codeenv.Options{MaxToolCalls: *sp.MaxToolCalls, MaxTurns: sp.MaxTurns, PerTestS: sp.PerTestS})

	out := Output{ProblemID: prob.ID, Split: sp.Split, ProblemIndex: sp.ProblemIndex, Kind: sp.Kind, Sample: sp.Sample,
		Temperature: *sp.Model.Temperature, AuditEvents: []string{}, TurnFinish: []string{}, TurnLog: []TurnRecord{},
		Settings: map[string]float64{"top_p": *sp.Model.TopP, "max_tokens_per_turn": float64(sp.Model.MaxTokensPerTurn),
			"max_total_tokens": float64(sp.Model.MaxTotalTokens), "max_tool_calls": float64(*sp.MaxToolCalls),
			"max_turns": float64(sp.MaxTurns), "per_test_s": sp.PerTestS}}
	var epSeed *int64
	if sp.GroupSeed != nil {
		s := codeenv.EpisodeSeed(*sp.GroupSeed, sp.Sample)
		epSeed = &s
		out.EpisodeSeed = epSeed
	}

	ctxMode := "off"
	tokURL := ""
	if sp.Model.MaxTotalTokens > 0 {
		ctxMode = "tokenize"
		if sp.Model.TokenizeURL == "off" {
			ctxMode = "estimate"
		} else {
			tokURL = tokenizeURL(sp.Model)
		}
	}
	end := "max_turns"
	turn := 0
	var last *llm.Response
	var lastObs string
	for !ep.Done {
		budget := sp.Model.MaxTokensPerTurn
		if sp.Model.MaxTotalTokens > 0 {
			// The RL repo knows len(ids) exactly. Here the next prompt is
			// counted with the server's own chat template (/tokenize), or
			// estimated from the previous turn's usage if that is missing.
			n := -1
			if ctxMode == "tokenize" {
				c, err := client.Tokenize(ctx, tokURL, toLLM(ep.Messages))
				if err == nil {
					n = c
				} else if ctx.Err() != nil {
					return worker.Outcome{}, ctx.Err()
				} else {
					ctxMode = "estimate" // the server has no /tokenize; stop asking
				}
			}
			if n < 0 && last != nil {
				n = last.PromptTokens + last.CompletionTokens + len(lastObs)/3 + 16
			}
			if n >= 0 {
				if turn > 0 && n >= sp.Model.MaxTotalTokens {
					end = "context_limit" // no room for the reply plus one more model token
					break
				}
				budget = min(budget, sp.Model.MaxTotalTokens-n)
				if budget <= 0 {
					end = "context_limit"
					break
				}
			}
		}
		var seed *int64
		if epSeed != nil {
			s := codeenv.TurnSeed(*epSeed, turn)
			seed = &s
		}
		resp, err := client.Chat(ctx, llm.Request{Messages: toLLM(ep.Messages), Temperature: *sp.Model.Temperature,
			TopP: *sp.Model.TopP, MaxTokens: budget, Stop: codeenv.StopTags, Seed: seed})
		if err != nil {
			if ctx.Err() != nil {
				return worker.Outcome{}, ctx.Err()
			}
			return worker.Outcome{}, fmt.Errorf("turn %d: %w", turn, err)
		}
		turn++
		last = &resp
		out.ModelS += resp.LatencyS
		out.RateLimiterWaitS += resp.RateWaitS
		out.ModelCallAttempts += resp.Attempts
		out.PromptTokens += resp.PromptTokens
		out.CompletionTokens += resp.CompletionTokens
		out.TurnFinish = append(out.TurnFinish, resp.FinishReason)
		out.TurnLog = append(out.TurnLog, TurnRecord{Response: resp, MaxTokens: budget, Seed: seed,
			Action: string(codeenv.ParseAction(resp.Text, prob.EntryPoint).Kind)})
		obs, done, err := ep.Step(ctx, resp.Text)
		if err != nil {
			if ctx.Err() != nil {
				return worker.Outcome{}, ctx.Err()
			}
			return worker.Outcome{}, err
		}
		if done {
			if ep.Submitted {
				end = "submit"
			}
			break
		}
		lastObs = *obs
	}
	out.ContextCheck = ctxMode
	reset, how := resetFunc(sb)
	out.Reset = how
	if !ep.Submitted {
		reset = nil
	}
	res, err := ep.Finish(ctx, reset)
	if err != nil {
		if ctx.Err() != nil {
			return worker.Outcome{}, ctx.Err()
		}
		return worker.Outcome{}, err
	}
	out.FinishReason = end
	out.Reward, out.HiddenPassed, out.HiddenFrac, out.PublicPassed = res.Reward, res.HiddenPassed, res.HiddenFrac, res.PublicPassed
	out.Submitted, out.NInvalid, out.ToolCalls, out.Turns = res.Submitted, res.NInvalid, res.ToolCalls, res.Turns
	out.ValidProtocol = codeenv.ValidProtocol(res.Submitted, res.NInvalid)
	out.ToolWaitS, out.HiddenS, out.FinalCode = res.ToolWaitS, res.HiddenS, res.FinalCode
	out.SandboxExecS = tim.total()
	if res.Hidden != nil {
		out.HiddenReason = res.Hidden.Reason
		out.AuditEvents = res.Hidden.AuditEvents
	}
	out.Transcript, out.TranscriptCut = capTranscript(ep.Messages, sp.TranscriptMaxChars)
	out.NMessages = len(ep.Messages)
	score := out.Reward
	return worker.Outcome{
		Passed: out.HiddenPassed, Score: &score, Output: out,
		Spans: map[string]float64{"model_s": out.ModelS, "sandbox_s": out.ToolWaitS + out.HiddenS, "turns": float64(out.Turns),
			"prompt_tokens": float64(out.PromptTokens), "completion_tokens": float64(out.CompletionTokens)},
	}, nil
}

// capTranscript keeps whole messages while they fit in maxChars, then
// truncates the first one that does not and drops the rest.
func capTranscript(ms []codeenv.Message, maxChars int) ([]codeenv.Message, bool) {
	out := make([]codeenv.Message, 0, len(ms))
	left := maxChars
	for _, m := range ms {
		if len(m.Content) <= left {
			out = append(out, m)
			left -= len(m.Content)
			continue
		}
		cut := m.Content[:left]
		for len(cut) > 0 && !utf8.ValidString(cut) {
			cut = cut[:len(cut)-1]
		}
		out = append(out, codeenv.Message{Role: m.Role, Content: cut + "\n...[transcript truncated]"})
		return out, true
	}
	return out, false
}

// timing sums the wall time of sandbox calls.
type timing struct {
	sandbox.Runner
	mu sync.Mutex
	s  float64
}

func (t *timing) Run(ctx context.Context, req sandbox.RunRequest) (sandbox.RunResult, error) {
	start := time.Now()
	r, err := t.Runner.Run(ctx, req)
	t.mu.Lock()
	t.s += time.Since(start).Seconds()
	t.mu.Unlock()
	return r, err
}

func (t *timing) total() float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.s
}
