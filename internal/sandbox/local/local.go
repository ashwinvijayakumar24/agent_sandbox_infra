// Package local runs requests as plain child processes on this machine. It is
// the development executor: it enforces a wall timeout, output caps, a clean
// environment and a fresh working directory, but it is not an isolation
// boundary. Capabilities says exactly what it enforces.
package local

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
)

// Runner executes requests as process groups in temporary directories.
type Runner struct {
	// BaseDir is where per-run working directories are created; "" means the
	// system temp directory.
	BaseDir string
	// sem bounds concurrent runs; nil means unbounded.
	sem chan struct{}
}

// New returns a Runner that allows at most maxConcurrency runs at once
// (0 means unbounded).
func New(baseDir string, maxConcurrency int) *Runner {
	r := &Runner{BaseDir: baseDir}
	if maxConcurrency > 0 {
		r.sem = make(chan struct{}, maxConcurrency)
	}
	return r
}

// Capabilities reports what this executor enforces on this OS.
func (r *Runner) Capabilities() []string {
	caps := []string{"wall_timeout", "cpu_limit", "file_size_limit", "clean_env", "fresh_workdir", "output_cap"}
	if runtime.GOOS == "linux" {
		caps = append(caps, "memory_limit")
	}
	return caps
}

// Close releases nothing; it exists to satisfy sandbox.Runner.
func (r *Runner) Close() error { return nil }

// ulimitWrapper applies per-process limits with the shell's ulimit and then
// execs the real command, so the limits apply before any untrusted code runs.
// RLIMIT_NPROC is deliberately not set: it counts every process of the user,
// so on a shared machine it would break unrelated work. The VM and pod
// backends enforce process limits with cgroups instead.
func ulimitWrapper(l sandbox.Limits) []string {
	parts := []string{
		fmt.Sprintf("ulimit -t %d", int(l.CPUS+0.999)),
		fmt.Sprintf("ulimit -n %d", l.MaxOpenFiles),
		fmt.Sprintf("ulimit -f %d", (l.MaxFileBytes+511)/512),
	}
	if runtime.GOOS == "linux" {
		parts = append(parts, fmt.Sprintf("ulimit -v %d", l.MemoryMB*1024))
	}
	script := strings.Join(parts, " 2>/dev/null; ") + ` 2>/dev/null; exec "$@"`
	return []string{"/bin/sh", "-c", script, "asi-sh"}
}

// Run writes the files into a fresh directory, runs the command there, and
// kills the whole process group when the wall timeout expires.
func (r *Runner) Run(ctx context.Context, req sandbox.RunRequest) (sandbox.RunResult, error) {
	if len(req.Cmd) == 0 {
		return sandbox.RunResult{}, errors.New("local: empty command")
	}
	if r.sem != nil {
		select {
		case r.sem <- struct{}{}:
			defer func() { <-r.sem }()
		case <-ctx.Done():
			return sandbox.RunResult{}, ctx.Err()
		}
	}
	lim := req.Limits.WithDefaults()
	work, err := os.MkdirTemp(r.BaseDir, "asi-run-")
	if err != nil {
		return sandbox.RunResult{}, fmt.Errorf("local: workdir: %w", err)
	}
	defer os.RemoveAll(work)

	for name, content := range req.Files {
		rel, err := sandbox.CleanRelPath(name)
		if err != nil {
			return sandbox.RunResult{}, fmt.Errorf("local: %q: %w", name, err)
		}
		if int64(len(content)) > lim.MaxFileBytes {
			return sandbox.RunResult{}, fmt.Errorf("local: %q exceeds max_file_bytes", name)
		}
		p := filepath.Join(work, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return sandbox.RunResult{}, err
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return sandbox.RunResult{}, err
		}
	}

	argv := append(ulimitWrapper(lim), req.Cmd...)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = work
	cmd.Env = []string{
		"PATH=/usr/local/bin:/usr/bin:/bin:/opt/homebrew/bin",
		"HOME=" + work,
		"TMPDIR=" + work,
		"LANG=C.UTF-8",
		"PYTHONDONTWRITEBYTECODE=1",
		"PYTHONHASHSEED=0",
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout := sandbox.NewCapBuffer(lim.MaxOutputBytes)
	stderr := sandbox.NewCapBuffer(lim.MaxOutputBytes)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if req.Stdin != nil {
		cmd.Stdin = strings.NewReader(*req.Stdin)
	}

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return sandbox.RunResult{ExitCode: nil, Stderr: err.Error(), WallS: time.Since(start).Seconds()}, nil
	}
	pgid := cmd.Process.Pid
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	timer := time.NewTimer(time.Duration(lim.WallS * float64(time.Second)))
	defer timer.Stop()
	timedOut := false
	var waitErr error
	select {
	case waitErr = <-done:
	case <-timer.C:
		timedOut = true
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		waitErr = <-done
	case <-ctx.Done():
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		if err := <-done; err != nil {
			return sandbox.RunResult{}, fmt.Errorf("%w (process: %v)", ctx.Err(), err)
		}
		return sandbox.RunResult{}, ctx.Err()
	}
	// Kill anything the command left running in its group.
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	wall := time.Since(start).Seconds()

	code := exitCode(cmd, waitErr)
	return sandbox.RunResult{
		ExitCode:        code,
		TimedOut:        timedOut,
		Stdout:          string(stdout.Bytes()),
		Stderr:          string(stderr.Bytes()),
		WallS:           wall,
		StdoutTruncated: stdout.Truncated(),
		StderrTruncated: stderr.Truncated(),
	}, nil
}

func exitCode(cmd *exec.Cmd, waitErr error) *int {
	st := cmd.ProcessState
	if st == nil {
		return nil
	}
	if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		c := -int(ws.Signal())
		return &c
	}
	c := st.ExitCode()
	_ = waitErr
	return &c
}

// String is used in logs.
func (r *Runner) String() string { return "local(" + strconv.Itoa(cap(r.sem)) + ")" }
