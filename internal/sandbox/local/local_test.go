package local

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
)

func run(t *testing.T, req sandbox.RunRequest) sandbox.RunResult {
	t.Helper()
	r := New("", 0)
	res, err := r.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return res
}

func TestRunsFilesAndStdin(t *testing.T) {
	in := "world"
	res := run(t, sandbox.RunRequest{
		Files: map[string]string{"a/b.txt": "hello"},
		Cmd:   []string{"/bin/sh", "-c", "cat a/b.txt; printf ' '; cat"},
		Stdin: &in,
	})
	if res.ExitCode == nil || *res.ExitCode != 0 || res.Stdout != "hello world" {
		t.Fatalf("got %+v", res)
	}
}

func TestExitCodeAndStderr(t *testing.T) {
	res := run(t, sandbox.RunRequest{Cmd: []string{"/bin/sh", "-c", "echo oops >&2; exit 3"}})
	if *res.ExitCode != 3 || strings.TrimSpace(res.Stderr) != "oops" {
		t.Fatalf("got %+v", res)
	}
}

func TestWallTimeoutKillsGroup(t *testing.T) {
	start := time.Now()
	res := run(t, sandbox.RunRequest{
		Cmd:    []string{"/bin/sh", "-c", "sleep 30 & sleep 30"},
		Limits: sandbox.Limits{WallS: 0.5},
	})
	if !res.TimedOut || time.Since(start) > 5*time.Second {
		t.Fatalf("expected timeout quickly, got %+v after %v", res, time.Since(start))
	}
	if res.ExitCode == nil || *res.ExitCode >= 0 {
		t.Fatalf("expected killed by signal, got %v", res.ExitCode)
	}
}

func TestOutputCap(t *testing.T) {
	res := run(t, sandbox.RunRequest{
		Cmd:    []string{"/bin/sh", "-c", "yes | head -c 100000"},
		Limits: sandbox.Limits{MaxOutputBytes: 1000},
	})
	if len(res.Stdout) != 1000 || !res.StdoutTruncated {
		t.Fatalf("len=%d truncated=%v", len(res.Stdout), res.StdoutTruncated)
	}
}

func TestRejectsEscapingPaths(t *testing.T) {
	r := New("", 0)
	for _, p := range []string{"../x", "/etc/x", "a/../../x", ""} {
		_, err := r.Run(context.Background(), sandbox.RunRequest{Files: map[string]string{p: "x"}, Cmd: []string{"true"}})
		if err == nil {
			t.Errorf("path %q accepted", p)
		}
	}
}

func TestFreshWorkdirAndCleanEnv(t *testing.T) {
	t.Setenv("ASI_SECRET", "leak")
	r1 := run(t, sandbox.RunRequest{Cmd: []string{"/bin/sh", "-c", "touch marker; echo ${ASI_SECRET:-none}"}})
	r2 := run(t, sandbox.RunRequest{Cmd: []string{"/bin/sh", "-c", "ls"}})
	if strings.TrimSpace(r1.Stdout) != "none" {
		t.Fatalf("env leaked: %q", r1.Stdout)
	}
	if strings.Contains(r2.Stdout, "marker") {
		t.Fatalf("workdir reused: %q", r2.Stdout)
	}
}

func TestMissingBinary(t *testing.T) {
	res := run(t, sandbox.RunRequest{Cmd: []string{"/nonexistent/bin"}})
	// The shell wrapper starts, then exec fails with 126 or 127 depending on the shell.
	if res.ExitCode == nil || (*res.ExitCode != 127 && *res.ExitCode != 126) {
		t.Fatalf("got %+v", res)
	}
}
