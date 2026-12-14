// Package sandbox defines the request and result types shared by every way of
// running untrusted code: the local executor, sandboxd inside a VM or pod, and
// the remote backends. The shapes mirror the RL repo's pts.sandbox.base so a
// trace recorded there replays here without translation.
package sandbox

import (
	"context"
	"errors"
	"path"
	"strings"
)

// Limits says what one execution may consume. Field names and JSON tags match
// pts.sandbox.base.ExecLimits.
type Limits struct {
	WallS          float64 `json:"wall_s"`
	CPUS           float64 `json:"cpu_s"`
	MemoryMB       int     `json:"memory_mb"`
	MaxProcs       int     `json:"max_procs"`
	MaxOutputBytes int     `json:"max_output_bytes"`
	MaxFileBytes   int64   `json:"max_file_bytes"`
	MaxOpenFiles   int     `json:"max_open_files"`
	Network        bool    `json:"network"`
}

// DefaultLimits returns the same defaults as pts ExecLimits().
func DefaultLimits() Limits {
	return Limits{
		WallS: 10, CPUS: 10, MemoryMB: 1024, MaxProcs: 32,
		MaxOutputBytes: 64_000, MaxFileBytes: 16_000_000, MaxOpenFiles: 256,
	}
}

// WithDefaults fills zero fields from DefaultLimits, so a partially specified
// request (as JSON often is) still gets bounded.
func (l Limits) WithDefaults() Limits {
	d := DefaultLimits()
	if l.WallS <= 0 {
		l.WallS = d.WallS
	}
	if l.CPUS <= 0 {
		l.CPUS = d.CPUS
	}
	if l.MemoryMB <= 0 {
		l.MemoryMB = d.MemoryMB
	}
	if l.MaxProcs <= 0 {
		l.MaxProcs = d.MaxProcs
	}
	if l.MaxOutputBytes <= 0 {
		l.MaxOutputBytes = d.MaxOutputBytes
	}
	if l.MaxFileBytes <= 0 {
		l.MaxFileBytes = d.MaxFileBytes
	}
	if l.MaxOpenFiles <= 0 {
		l.MaxOpenFiles = d.MaxOpenFiles
	}
	return l
}

// RunRequest writes Files into a fresh working directory and runs Cmd there.
// Stdin carries secrets (hidden tests, the grading nonce) that must not touch
// the working directory.
type RunRequest struct {
	Files  map[string]string `json:"files"`
	Cmd    []string          `json:"cmd"`
	Stdin  *string           `json:"stdin,omitempty"`
	Limits Limits            `json:"limits"`
}

// RunResult mirrors pts.sandbox.base.ExecResult. ExitCode is nil when the
// command never started; a negative value is the signal that killed it.
type RunResult struct {
	ExitCode        *int    `json:"exit_code"`
	TimedOut        bool    `json:"timed_out"`
	Stdout          string  `json:"stdout"`
	Stderr          string  `json:"stderr"`
	WallS           float64 `json:"wall_s"`
	StdoutTruncated bool    `json:"stdout_truncated"`
	StderrTruncated bool    `json:"stderr_truncated"`
}

// Runner is anything that can execute a RunRequest in isolation.
type Runner interface {
	Run(ctx context.Context, req RunRequest) (RunResult, error)
	// Capabilities lists the protections actually enforced, using the same
	// names as pts: wall_timeout, cpu_limit, memory_limit, process_limit,
	// file_size_limit, clean_env, fresh_workdir, no_network, fs_write_isolation.
	Capabilities() []string
	Close() error
}

// ErrBadPath is returned for file names that are absolute or escape the
// working directory.
var ErrBadPath = errors.New("sandbox: file path must be relative and stay inside the working directory")

// CleanRelPath validates a file name from a request and returns its cleaned
// form. It rejects absolute paths, "..", and empty names.
func CleanRelPath(name string) (string, error) {
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsRune(name, 0) {
		return "", ErrBadPath
	}
	c := path.Clean(name)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", ErrBadPath
	}
	return c, nil
}
