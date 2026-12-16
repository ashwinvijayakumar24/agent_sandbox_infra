// Package worker runs assigned attempts: it starts each one, runs the agent
// against the attempt's sandbox, heartbeats the lease, and commits the
// result with its fencing token (docs/PLAN.md section 2.4).
package worker

import (
	"context"

	"connectrpc.com/connect"

	"encoding/json"
	"errors"
	"fmt"
	sandboxdv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1"
	"log/slog"
	"sync"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/metrics"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/replay"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/trace"
)

// Config tunes a worker.
type Config struct {
	ID       string
	Node     string
	Capacity int
	Poll     time.Duration
}

// Worker runs attempts.
type Worker struct {
	S   *store.Store
	Cfg Config
	Log *slog.Logger
	// Agents maps a task spec's "agent" field to an implementation. The
	// replay agent is registered by default.
	Agents map[string]Agent

	mu       sync.Mutex
	inflight map[string]bool
	wg       sync.WaitGroup
}

// Agent runs one task against a sandbox and returns its outcome.
type Agent interface {
	Run(ctx context.Context, spec json.RawMessage, sb sandbox.Runner) (Outcome, error)
}

// Outcome is what an agent produced. Err-free outcomes are committed as
// SUCCEEDED or FAILED; a returned error is an infrastructure failure.
type Outcome struct {
	Passed bool
	Score  *float64
	Output any
	Spans  map[string]float64
}

// TaskSpec is the envelope of every task spec.
type TaskSpec struct {
	Agent string `json:"agent"`
}

// New returns a worker with the replay agent registered.
func New(s *store.Store, cfg Config, log *slog.Logger) *Worker {
	if cfg.Poll <= 0 {
		cfg.Poll = 50 * time.Millisecond
	}
	return &Worker{S: s, Cfg: cfg, Log: log, Agents: map[string]Agent{"replay": ReplayAgent{}}, inflight: map[string]bool{}}
}

// Run loops until ctx ends, then waits for running attempts to stop.
func (w *Worker) Run(ctx context.Context) error {
	if err := w.S.HeartbeatWorker(ctx, w.Cfg.ID, w.Cfg.Node, w.Cfg.Capacity); err != nil {
		return err
	}
	t := time.NewTicker(w.Cfg.Poll)
	defer t.Stop()
	lastHB := time.Now()
	for {
		select {
		case <-ctx.Done():
			w.wg.Wait()
			_ = w.S.RemoveWorker(context.Background(), w.Cfg.ID)
			return nil
		case <-t.C:
		}
		if time.Since(lastHB) > time.Second {
			if err := w.S.HeartbeatWorker(ctx, w.Cfg.ID, w.Cfg.Node, w.Cfg.Capacity); err != nil {
				w.Log.Warn("worker heartbeat", "err", err)
			}
			lastHB = time.Now()
		}
		ws, err := w.S.PollAssigned(ctx, w.Cfg.ID)
		if err != nil {
			if ctx.Err() == nil {
				w.Log.Warn("poll", "err", err)
			}
			continue
		}
		for _, x := range ws {
			key := fmt.Sprintf("%s#%d", x.TaskID, x.Attempt)
			w.mu.Lock()
			if w.inflight[key] {
				w.mu.Unlock()
				continue
			}
			w.inflight[key] = true
			w.mu.Unlock()
			w.wg.Add(1)
			go func(x store.Work, key string) {
				defer func() {
					w.mu.Lock()
					delete(w.inflight, key)
					w.mu.Unlock()
					w.wg.Done()
				}()
				w.attempt(ctx, x)
			}(x, key)
		}
	}
}

// attempt runs one attempt end to end.
func (w *Worker) attempt(parent context.Context, x store.Work) {
	metrics.WorkerInflight.Inc()
	defer metrics.WorkerInflight.Dec()
	if err := w.S.StartAttempt(parent, x); err != nil {
		if !errors.Is(err, store.ErrFenced) {
			w.Log.Warn("start attempt", "task", x.TaskID, "err", err)
		}
		return
	}
	started := time.Now()
	if !x.AssignedAt.IsZero() {
		metrics.ClaimToStart.Observe(started.Sub(x.AssignedAt).Seconds())
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	// Heartbeat the lease every third of the heartbeat timeout. A fenced
	// heartbeat means another attempt owns the task now: stop immediately.
	lost := make(chan struct{})
	go func() {
		t := time.NewTicker(time.Duration(x.HeartbeatS / 3 * float64(time.Second)))
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				err := w.S.Heartbeat(ctx, x.TaskID, x.Attempt, x.HeartbeatS)
				if errors.Is(err, store.ErrFenced) {
					metrics.LostLeases.Inc()
					close(lost)
					cancel()
					return
				}
			}
		}
	}()

	var spec TaskSpec
	if err := json.Unmarshal(x.Spec, &spec); err != nil {
		w.finishInfra(x, "bad task spec: "+err.Error())
		return
	}
	agent, ok := w.Agents[spec.Agent]
	if !ok {
		w.finishInfra(x, "unknown agent "+spec.Agent)
		return
	}
	sb, err := sandboxd.NewRunner(x.Endpoint)
	if err != nil {
		w.finishInfra(x, err.Error())
		return
	}
	defer func() { _ = sb.Close() }() // sandboxes are single-use
	out, err := agent.Run(ctx, x.Spec, sb)
	select {
	case <-lost:
		metrics.WorkerAttempts.WithLabelValues("lost").Inc()
		return
	default:
	}
	if parent.Err() != nil {
		return // shutting down; the lease will expire and the task is retried
	}
	if err != nil {
		w.finishInfra(x, err.Error())
		return
	}
	cancel() // stop heartbeating before the commit
	state := store.Failed
	if out.Passed {
		state = store.Succeeded
	}
	body, _ := json.Marshal(out.Output)
	if out.Spans == nil {
		out.Spans = map[string]float64{}
	}
	out.Spans["attempt_s"] = time.Since(started).Seconds()
	timings, _ := json.Marshal(out.Spans)
	cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer ccancel()
	kept, err := w.S.Commit(cctx, x.TaskID, x.Attempt, state, out.Score, body, timings)
	if err == nil && kept {
		w.resetAndReturn(cctx, sb, x.SandboxID)
	}
	switch {
	case errors.Is(err, store.ErrFenced):
		metrics.RejectedCommits.Inc()
		metrics.WorkerAttempts.WithLabelValues("rejected").Inc()
	case err != nil:
		w.Log.Warn("commit", "task", x.TaskID, "err", err)
		metrics.WorkerAttempts.WithLabelValues("commit_error").Inc()
	default:
		metrics.WorkerAttempts.WithLabelValues(state).Inc()
	}
}

// resetAndReturn wipes a kept sandbox and returns it to the pool for the
// same run; a sandbox that fails to reset is drained instead.
func (w *Worker) resetAndReturn(ctx context.Context, sb *sandboxd.Runner, id string) {
	start := time.Now()
	res, err := sb.C.Reset(ctx, connect.NewRequest(&sandboxdv1.ResetRequest{}))
	if err != nil {
		w.Log.Warn("reset sandbox", "sandbox", id, "err", err)
		metrics.SandboxResets.WithLabelValues("failed").Inc()
		_ = w.S.DrainSandbox(ctx, id)
		return
	}
	metrics.SandboxResetSeconds.Observe(time.Since(start).Seconds())
	outcome := "full"
	if !res.Msg.Full {
		outcome = "partial" // stray processes could not be killed
	}
	metrics.SandboxResets.WithLabelValues(outcome).Inc()
	if err := w.S.ReturnSandbox(ctx, id); err != nil {
		w.Log.Warn("return sandbox", "sandbox", id, "err", err)
	}
}

func (w *Worker) finishInfra(x store.Work, reason string) {
	metrics.WorkerAttempts.WithLabelValues("infra_failed").Inc()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := w.S.InfraFail(ctx, x.TaskID, x.Attempt, reason); err != nil && !errors.Is(err, store.ErrFenced) {
		w.Log.Warn("infra fail", "task", x.TaskID, "err", err)
	}
}

// ReplaySpec is the task spec of the replay agent.
type ReplaySpec struct {
	Agent        string        `json:"agent"`
	Episode      trace.Episode `json:"episode"`
	LatencyScale float64       `json:"latency_scale"`
	Python       string        `json:"python,omitempty"`
	Recheck      int           `json:"recheck,omitempty"`
}

// ReplayAgent replays a recorded episode. The task passes if every compared
// observation matches the recording; a transport error is an infra failure.
type ReplayAgent struct{}

// Run implements Agent.
func (ReplayAgent) Run(ctx context.Context, raw json.RawMessage, sb sandbox.Runner) (Outcome, error) {
	var sp ReplaySpec
	if err := json.Unmarshal(raw, &sp); err != nil {
		return Outcome{}, err
	}
	res := replay.Episode(ctx, timed{sb}, sp.Episode, replay.Options{LatencyScale: sp.LatencyScale, Python: sp.Python, Recheck: sp.Recheck})
	if ctx.Err() != nil {
		return Outcome{}, ctx.Err()
	}
	mism, compared, nondet := 0, 0, 0
	type diag struct {
		Step      int    `json:"step"`
		WantLen   int    `json:"want_stdout_len"`
		GotLen    int    `json:"got_stdout_len"`
		WantRC    *int   `json:"want_exit_code"`
		GotRC     *int   `json:"got_exit_code"`
		GotStdout string `json:"got_stdout,omitempty"`
	}
	var diags []diag
	for _, s := range res.Steps {
		if s.Err != "" {
			return Outcome{}, fmt.Errorf("sandbox call failed: %s", s.Err)
		}
		if s.Compared {
			compared++
			switch {
			case !s.Match && s.Nondeterministic:
				nondet++
			case !s.Match:
				mism++
				d := diag{Step: s.Step, WantLen: s.Recorded.StdoutLen, GotLen: s.Got.StdoutLen, WantRC: s.Recorded.ExitCode, GotRC: s.Got.ExitCode}
				if s.Got.Stdout != nil {
					d.GotStdout = *s.Got.Stdout
					if len(d.GotStdout) > 4000 {
						d.GotStdout = d.GotStdout[:4000]
					}
				}
				diags = append(diags, d)
			}
		}
	}
	score := 1.0
	if compared > 0 {
		score = 1 - float64(mism)/float64(compared)
	}
	return Outcome{
		Passed: mism == 0, Score: &score,
		Output: map[string]any{"steps": len(res.Steps), "compared": compared, "mismatches": mism, "nondeterministic": nondet, "class": sp.Episode.Class,
			"episode": sp.Episode.ID, "mismatch_steps": diags},
		Spans: map[string]float64{"model_s": res.ModelS, "sandbox_s": res.SandboxS},
	}, nil
}

// timed records each sandbox call's latency.
type timed struct{ sandbox.Runner }

func (t timed) Run(ctx context.Context, req sandbox.RunRequest) (sandbox.RunResult, error) {
	start := time.Now()
	r, err := t.Runner.Run(ctx, req)
	metrics.SandboxCallSeconds.Observe(time.Since(start).Seconds())
	return r, err
}
