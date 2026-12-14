package replay

import (
	"context"
	"testing"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox/local"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/synth"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/trace"
)

func TestRewriteCmd(t *testing.T) {
	got := RewriteCmd([]string{"/home/u/envs/grpo/bin/python3.11", "-I"}, "python3")
	if got[0] != "python3" || got[1] != "-I" {
		t.Fatalf("got %v", got)
	}
	if RewriteCmd([]string{"/bin/sh"}, "python3")[0] != "/bin/sh" {
		t.Fatal("non-python command rewritten")
	}
}

func TestRecordThenReplayMatches(t *testing.T) {
	ctx := context.Background()
	r := local.New("", 4)
	cfg := synth.DefaultConfig()
	cfg.Medium = 0 // keep the test fast
	eps := synth.Generate(12, cfg)
	if err := synth.Record(ctx, r, eps); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	res := All(ctx, r, eps, 4, Options{LatencyScale: 0}, nil)
	rep := Summarize(res, time.Since(start))
	if rep.Errors != 0 || rep.Mismatches != 0 || rep.Compared == 0 {
		t.Fatalf("report %+v", rep)
	}
}

// flaky returns different stdout on every call, to prove mismatches are caught.
type flaky struct{ n int }

func (f *flaky) Run(ctx context.Context, req sandbox.RunRequest) (sandbox.RunResult, error) {
	f.n++
	z := 0
	return sandbox.RunResult{ExitCode: &z, Stdout: string(rune('a' + f.n))}, nil
}
func (f *flaky) Capabilities() []string { return nil }
func (f *flaky) Close() error           { return nil }

func TestMismatchDetected(t *testing.T) {
	z := 0
	ep := trace.Episode{ID: "x", Steps: []trace.Step{{Run: sandbox.RunRequest{Cmd: []string{"x"}}, Obs: trace.Observation{ExitCode: &z, StdoutSHA: trace.Hash("a")}}}}
	res := All(context.Background(), &flaky{}, []trace.Episode{ep}, 1, Options{}, nil)
	rep := Summarize(res, time.Second)
	if rep.Mismatches != 1 || rep.MismatchRate != 1 {
		t.Fatalf("report %+v", rep)
	}
}
