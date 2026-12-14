// Package bench holds the run summary shared by asi-bench and asi-chaos.
package bench

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/benchrec"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/stats"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/trace"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/worker"
)

// Summary is written to summary.json.
type Summary struct {
	RunID             string             `json:"run_id"`
	Tasks             int                `json:"tasks"`
	ByState           map[string]int     `json:"by_state"`
	WallS             float64            `json:"wall_s"`
	TrajPerHour       float64            `json:"trajectories_per_hour"`
	QueueWaitP50S     float64            `json:"queue_wait_p50_s"`
	QueueWaitP99S     float64            `json:"queue_wait_p99_s"`
	RunTimeP50S       float64            `json:"run_time_p50_s"`
	RunTimeP99S       float64            `json:"run_time_p99_s"`
	TaskLatencyP50S   float64            `json:"task_latency_p50_s"`
	TaskLatencyP99S   float64            `json:"task_latency_p99_s"`
	SandboxCreateP50S float64            `json:"sandbox_create_p50_s"`
	RetriedTasks      int                `json:"retried_tasks"`
	RecoveredTasks    int                `json:"recovered_tasks"`
	Mismatches        int                `json:"observation_mismatches"`
	Nondeterministic  int                `json:"nondeterministic_steps"`
	MismatchEpisodes  []string           `json:"mismatch_episodes,omitempty"`
	Integrity         store.Integrity    `json:"integrity"`
	Pass              bool               `json:"integrity_pass"`
	Extra             map[string]float64 `json:"extra,omitempty"`
	Stream            *StreamStats       `json:"stream,omitempty"`
}

func LoadTraces(p string) ([]trace.Episode, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	var eps []trace.Episode
	if st.IsDir() {
		eps, err = trace.ReadDir(p)
	} else {
		eps, err = trace.ReadFile(p)
	}
	if err == nil && len(eps) == 0 {
		err = fmt.Errorf("no episodes in %s", p)
	}
	return eps, err
}

func Summarize(ctx context.Context, s *store.Store, runID string) (Summary, error) {
	st, err := s.GetRun(ctx, runID)
	if err != nil {
		return Summary{}, err
	}
	tt, err := s.RunTimings(ctx, runID)
	if err != nil {
		return Summary{}, err
	}
	in, err := s.CheckRun(ctx, runID)
	if err != nil {
		return Summary{}, err
	}
	sum := Summary{RunID: runID, Tasks: len(tt), ByState: st.ByState, Integrity: in}
	var qw, rt, lat, cr []float64
	var first, last time.Time
	for _, t := range tt {
		if t.ResultAt == nil {
			continue
		}
		if first.IsZero() || t.Created.Before(first) {
			first = t.Created
		}
		if t.ResultAt.After(last) {
			last = *t.ResultAt
		}
		lat = append(lat, t.ResultAt.Sub(t.Created).Seconds())
		if t.FirstAssigned != nil {
			qw = append(qw, t.FirstAssigned.Sub(t.Created).Seconds())
		}
		if t.LastStarted != nil {
			rt = append(rt, t.ResultAt.Sub(*t.LastStarted).Seconds())
		}
		if t.SandboxCreate != nil {
			cr = append(cr, *t.SandboxCreate)
		}
		if t.InfraFailures > 0 {
			sum.RetriedTasks++
			if t.State == store.Succeeded || t.State == store.Failed {
				sum.RecoveredTasks++
			}
		}
		var o struct {
			Mismatches       int
			Nondeterministic int
			Episode          string
		}
		if json.Unmarshal(t.Output, &o) == nil {
			sum.Mismatches += o.Mismatches
			sum.Nondeterministic += o.Nondeterministic
			if o.Mismatches > 0 && len(sum.MismatchEpisodes) < 50 {
				sum.MismatchEpisodes = append(sum.MismatchEpisodes, o.Episode)
			}
		}
	}
	sum.WallS = last.Sub(first).Seconds()
	if sum.WallS > 0 {
		sum.TrajPerHour = float64(len(lat)) / sum.WallS * 3600
	}
	p := func(xs []float64, q float64) float64 {
		v := stats.Percentile(xs, q)
		if v != v {
			return 0
		}
		return v
	}
	sum.QueueWaitP50S, sum.QueueWaitP99S = p(qw, 50), p(qw, 99)
	sum.RunTimeP50S, sum.RunTimeP99S = p(rt, 50), p(rt, 99)
	sum.TaskLatencyP50S, sum.TaskLatencyP99S = p(lat, 50), p(lat, 99)
	sum.SandboxCreateP50S = p(cr, 50)
	sum.Pass = in.NonTerminal == 0 && in.DuplicateResult == 0 && in.Results == in.Tasks
	return sum, nil
}

// Submit creates a replay run with n tasks cycling through eps.
func Submit(ctx context.Context, s *store.Store, name, tenant, pool string, priority int, eps []trace.Episode, n int,
	latencyScale float64, python string, heartbeatS float64, infraRetries, maxConc, reuseMax, recheck int, spec []byte) (string, error) {
	return SubmitAt(ctx, s, name, tenant, pool, priority, eps, n, latencyScale, python, heartbeatS, infraRetries, maxConc, reuseMax, recheck, spec, 0)
}

// SubmitAt is Submit with an open-loop arrival process: with rate > 0,
// tasks are added at that many per second (in 100 ms batches) and SubmitAt
// returns once the last one is queued. Every task is queued at its own
// arrival time, so queue wait measures the system, not the backlog.
func SubmitAt(ctx context.Context, s *store.Store, name, tenant, pool string, priority int, eps []trace.Episode, n int,
	latencyScale float64, python string, heartbeatS float64, infraRetries, maxConc, reuseMax, recheck int, spec []byte, rate float64) (string, error) {
	tasks := make([][]byte, n)
	for i := range tasks {
		b, _ := json.Marshal(worker.ReplaySpec{Agent: "replay", Episode: eps[i%len(eps)], LatencyScale: latencyScale, Python: python, Recheck: recheck})
		tasks[i] = b
	}
	runID := fmt.Sprintf("%s-%d", name, time.Now().UnixNano())
	first := tasks
	if rate > 0 {
		first = nil
	}
	_, _, err := s.CreateRun(ctx, store.RunSpec{ID: runID, Tenant: tenant, Kind: "bench", Priority: priority, Pool: pool,
		Spec: spec, MaxConcurrent: maxConc, InfraRetries: infraRetries, HeartbeatS: heartbeatS, TaskTimeoutS: 600, ReuseMax: reuseMax,
		Tasks: first, ExpectTasks: n})
	if err != nil || rate <= 0 {
		return runID, err
	}
	start := time.Now()
	sent := 0
	for sent < n {
		due := int(time.Since(start).Seconds() * rate)
		if due > n {
			due = n
		}
		if due > sent {
			if err := s.AppendTasks(ctx, runID, tasks[sent:due]); err != nil {
				return runID, err
			}
			sent = due
		}
		select {
		case <-ctx.Done():
			return runID, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return runID, nil
}

// Wait polls until no task of the run is active or the deadline passes.
func Wait(ctx context.Context, s *store.Store, runID string, deadline time.Time, logf func(string, ...any)) error {
	for {
		st, err := s.GetRun(ctx, runID)
		if err != nil {
			return err
		}
		active := st.ByState[store.Pending] + st.ByState[store.Assigned] + st.ByState[store.Running]
		if logf != nil {
			logf("%s: %v", runID, st.ByState)
		}
		if active == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("run %s still has %d active tasks at the deadline", runID, active)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// WriteRunFolder writes config, summary and per-task timings.
func WriteRunFolder(ctx context.Context, s *store.Store, root, name string, config any, sum Summary) (string, error) {
	r, _, err := benchrecNew(root, name, config)
	if err != nil {
		return "", err
	}
	if err := r.WriteJSON("summary.json", sum); err != nil {
		return "", err
	}
	tt, err := s.RunTimings(ctx, sum.RunID)
	if err != nil {
		return "", err
	}
	f, err := os.Create(r.Dir + "/raw/tasks.jsonl")
	if err != nil {
		return "", err
	}
	enc := json.NewEncoder(f)
	for _, t := range tt {
		_ = enc.Encode(t)
	}
	return r.Dir, f.Close()
}

var benchrecNew = benchrec.New
