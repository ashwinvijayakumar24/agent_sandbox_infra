// Package replay is the mock agent. It replays recorded episodes against a
// sandbox.Runner: it sleeps for the recorded model latency (scaled), sends the
// recorded sandbox calls, and checks that each observation matches the
// recording. A mismatch means the sandbox behaved differently from the one the
// trace was recorded on.
package replay

import (
	"context"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/trace"
)

// Options controls a replay.
type Options struct {
	// LatencyScale multiplies recorded model latency: 0 stresses the sandbox
	// path alone, 1 is realistic.
	LatencyScale float64
	// Python replaces a recorded interpreter path in cmd[0] (the RL repo
	// records the host's sys.executable). Empty leaves commands unchanged.
	Python string
	// Recheck is how many extra times a mismatching step is rerun to test
	// whether its output is deterministic. Steps whose reruns disagree with
	// each other are reported as nondeterministic, not as mismatches.
	// Zero disables the check.
	Recheck int
}

var pythonPath = regexp.MustCompile(`^python(3(\.\d+)?)?$`)

// ResolvePython returns the absolute, symlink-free path of an interpreter,
// or the input unchanged if it cannot be resolved. The RL repo's
// LocalSandbox runs os.path.realpath(sys.executable), and the interpreter's
// own path shows up in tracebacks, so a faithful local replay does the same.
func ResolvePython(p string) string {
	lp, err := exec.LookPath(p)
	if err != nil {
		return p
	}
	rp, err := filepath.EvalSymlinks(lp)
	if err != nil {
		return p
	}
	if abs, err := filepath.Abs(rp); err == nil {
		return abs
	}
	return rp
}

// RewriteCmd returns the command with a recorded interpreter path replaced.
func RewriteCmd(cmd []string, python string) []string {
	if python == "" || len(cmd) == 0 || !pythonPath.MatchString(filepath.Base(cmd[0])) {
		return cmd
	}
	out := append([]string(nil), cmd...)
	out[0] = python
	return out
}

// StepResult is the outcome of one replayed sandbox call.
type StepResult struct {
	Step     int
	Recorded trace.Observation
	Got      trace.Observation
	Err      string
	// Compared is false when the recording or the replay timed out, since a
	// killed process's partial output is not expected to be deterministic.
	Compared bool
	Match    bool
	// Nondeterministic is set when a mismatching step's reruns produced
	// different output from each other: the program itself is not
	// deterministic (for example, it prints a set under hash randomization).
	Nondeterministic bool
	Rechecks         int
}

// EpisodeResult is the outcome of one replayed episode.
type EpisodeResult struct {
	ID       string
	Class    string
	Steps    []StepResult
	Start    time.Time
	End      time.Time
	ModelS   float64
	SandboxS float64
}

// Episode replays one episode, running each group's calls concurrently.
func Episode(ctx context.Context, r sandbox.Runner, ep trace.Episode, opt Options) EpisodeResult {
	res := EpisodeResult{ID: ep.ID, Class: ep.Class, Start: time.Now(), Steps: make([]StepResult, len(ep.Steps))}
	for _, group := range ep.Groups() {
		lat := ep.Steps[group[0]].ModelLatencyS * opt.LatencyScale
		if lat > 0 {
			t := time.NewTimer(time.Duration(lat * float64(time.Second)))
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				res.End = time.Now()
				return res
			}
			res.ModelS += lat
		}
		gs := time.Now()
		var wg sync.WaitGroup
		for _, i := range group {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				st := ep.Steps[i]
				req := st.Run
				req.Cmd = RewriteCmd(req.Cmd, opt.Python)
				sr := StepResult{Step: i, Recorded: st.Obs}
				out, err := r.Run(ctx, req)
				if err != nil {
					sr.Err = err.Error()
				} else {
					sr.Got = trace.ObserveVersion(ep.Version, out)
					sr.Compared = !st.Obs.TimedOut && !out.TimedOut
					sr.Match = sr.Compared && st.Obs.Matches(sr.Got)
					if sr.Compared && !sr.Match {
						sr.Nondeterministic, sr.Rechecks = recheck(ctx, r, req, sr.Got, opt.Recheck, ep.Version)
					}
				}
				// Keep output text only where it helps debugging.
				sr.Recorded = sr.Recorded.WithoutText()
				if sr.Match || sr.Err != "" {
					sr.Got = sr.Got.WithoutText()
				}
				res.Steps[i] = sr
			}(i)
		}
		wg.Wait()
		res.SandboxS += time.Since(gs).Seconds()
	}
	res.End = time.Now()
	return res
}

// recheck reruns a step up to n times and reports whether any rerun's
// stdout differs from the first replay's.
func recheck(ctx context.Context, r sandbox.Runner, req sandbox.RunRequest, first trace.Observation, n, version int) (bool, int) {
	for k := 1; k <= n; k++ {
		out, err := r.Run(ctx, req)
		if err != nil || out.TimedOut {
			return false, k
		}
		got := trace.ObserveVersion(version, out)
		if got.StdoutSHA != first.StdoutSHA || !intEq(got.ExitCode, first.ExitCode) {
			return true, k
		}
	}
	return false, n
}

func intEq(a, b *int) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

// All replays episodes with at most concurrency in flight and calls onDone
// (if non-nil) as each finishes.
func All(ctx context.Context, r sandbox.Runner, eps []trace.Episode, concurrency int, opt Options, onDone func(EpisodeResult)) []EpisodeResult {
	if concurrency <= 0 {
		concurrency = 1
	}
	out := make([]EpisodeResult, len(eps))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i := range eps {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return out[:i]
		}
		wg.Add(1)
		go func(i int) {
			defer func() { <-sem; wg.Done() }()
			er := Episode(ctx, r, eps[i], opt)
			out[i] = er
			if onDone != nil {
				mu.Lock()
				onDone(er)
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	return out
}
