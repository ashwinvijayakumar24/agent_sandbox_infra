// Package local runs requests as plain child processes on this machine. It is
// the development executor: it enforces a wall timeout, output caps, a clean
// environment and a fresh working directory, but it is not an isolation
// boundary. Capabilities says exactly what it enforces.
package local

import (
	"context"
	"fmt"
	"os"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox/proc"
)

// Runner executes requests as process groups in temporary directories.
type Runner struct {
	// BaseDir is where per-run working directories are created; "" means the
	// system temp directory.
	BaseDir string
	Opt     proc.Options
	sem     chan struct{}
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
func (r *Runner) Capabilities() []string { return r.Opt.Capabilities() }

// Close releases nothing; it exists to satisfy sandbox.Runner.
func (r *Runner) Close() error { return nil }

// Run writes the files into a fresh directory and runs the command there.
func (r *Runner) Run(ctx context.Context, req sandbox.RunRequest) (sandbox.RunResult, error) {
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
	files := make(map[string][]byte, len(req.Files))
	for k, v := range req.Files {
		files[k] = []byte(v)
	}
	if _, err := proc.WriteFiles(work, files, lim.MaxFileBytes, r.Opt.Credential); err != nil {
		return sandbox.RunResult{}, fmt.Errorf("local: %w", err)
	}
	return proc.Run(ctx, work, req.Cmd, req.Stdin, lim, r.Opt)
}
