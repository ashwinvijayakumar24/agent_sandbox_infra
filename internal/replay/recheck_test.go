package replay

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/trace"
)

// fakeRunner returns output from a function of the call count.
type fakeRunner struct {
	n   atomic.Int64
	out func(n int64) string
}

func (f *fakeRunner) Run(ctx context.Context, req sandbox.RunRequest) (sandbox.RunResult, error) {
	zero := 0
	return sandbox.RunResult{ExitCode: &zero, Stdout: f.out(f.n.Add(1))}, nil
}
func (f *fakeRunner) Capabilities() []string { return nil }
func (f *fakeRunner) Close() error           { return nil }

func episode(recorded string) trace.Episode {
	zero := 0
	obs := trace.Observe(sandbox.RunResult{ExitCode: &zero, Stdout: recorded})
	return trace.Episode{Version: trace.Version, ID: "e", Steps: []trace.Step{{Run: sandbox.RunRequest{Cmd: []string{"x"}}, Obs: obs}}}
}

func TestRecheckClassifiesFlakySteps(t *testing.T) {
	ctx := context.Background()
	// Output changes on every call: the program is nondeterministic.
	flaky := &fakeRunner{out: func(n int64) string { return fmt.Sprintf("{%d}", n) }}
	r := Episode(ctx, flaky, episode("{0}"), Options{Recheck: 3})
	s := r.Steps[0]
	if s.Match || !s.Nondeterministic || s.Rechecks != 1 {
		t.Fatalf("flaky step: %+v", s)
	}
	// Output is stable but differs from the recording: a real mismatch.
	stable := &fakeRunner{out: func(int64) string { return "B" }}
	r = Episode(ctx, stable, episode("A"), Options{Recheck: 3})
	s = r.Steps[0]
	if s.Match || s.Nondeterministic || s.Rechecks != 3 || s.Got.Stdout == nil || *s.Got.Stdout != "B" {
		t.Fatalf("stable mismatch: %+v", s)
	}
	rep := Summarize([]EpisodeResult{r}, 1)
	if rep.Mismatches != 1 || rep.Nondeterministic != 0 {
		t.Fatalf("report %+v", rep)
	}
	// Matching steps do not keep output text.
	r = Episode(ctx, stable, episode("B"), Options{Recheck: 3})
	if !r.Steps[0].Match || r.Steps[0].Got.Stdout != nil || r.Steps[0].Recorded.Stdout != nil {
		t.Fatalf("matching step kept text: %+v", r.Steps[0])
	}
}

// Traces that carry text are compared after re-normalizing both sides, so a
// normalization rule added later applies to old recordings too.
func TestMatchesRenormalizesText(t *testing.T) {
	zero := 0
	raw := `File "/storage/home/u/env/lib/python3.12/re/__init__.py"`
	old := trace.Observation{ExitCode: &zero, StdoutSHA: "stale-hash", Stdout: &raw}
	got := trace.Observe(sandbox.RunResult{ExitCode: &zero, Stdout: `File "/usr/local/lib/python3.12/re/__init__.py"`})
	if !old.Matches(got) {
		t.Fatal("re-normalized text should match")
	}
}

// A version 1 trace stored hashes under version 1 rules; identical output
// must still match after later versions added normalization rules.
func TestOldVersionHashesStillMatch(t *testing.T) {
	zero := 0
	out := `File "/storage/x/lib/python3.12/re/__init__.py", line 1`
	ep := trace.Episode{Version: 1, ID: "old", Steps: []trace.Step{{
		Run: sandbox.RunRequest{Cmd: []string{"x"}},
		Obs: trace.Observation{ExitCode: &zero, StdoutSHA: trace.HashVersion(1, out), StdoutLen: len(out)},
	}}}
	r := Episode(context.Background(), &fakeRunner{out: func(int64) string { return out }}, ep, Options{})
	if !r.Steps[0].Match {
		t.Fatalf("identical output did not match its version 1 hash: %+v", r.Steps[0])
	}
}
