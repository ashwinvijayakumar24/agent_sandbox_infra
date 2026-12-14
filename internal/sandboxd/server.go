// Package sandboxd is the daemon that runs inside every sandbox. It executes
// commands for the worker and reports which protections it enforces.
package sandboxd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"connectrpc.com/connect"

	sandboxdv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1/sandboxdv1connect"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox/proc"
)

// Version is reported by Health.
const Version = "0.1.0"

// Config configures the daemon.
type Config struct {
	// SessionDir is the persistent directory for Exec, WriteFiles and ReadFile.
	SessionDir string
	// RunBase is where Run creates its fresh per-call directories.
	RunBase string
	// SandboxID is reported by Health so the node agent can match a VM to a
	// sandbox record.
	SandboxID string
	// MaxConcurrent bounds concurrent Run and Exec calls (0 = unbounded).
	MaxConcurrent int
	Proc          proc.Options
	// ExtraCapabilities are protections enforced outside the process, such
	// as no_network when the sandbox has no network interface.
	ExtraCapabilities []string
	// PodPIDNamespace says this sandbox shares a process namespace with only
	// its own pod (Kubernetes shareProcessNamespace, one container), so every
	// process visible except PID 1, the pod's pause process, belongs to the
	// sandbox. Reset may then kill them all even though sandboxd is not PID 1.
	// Never set it on a shared host: Reset would kill unrelated processes.
	PodPIDNamespace bool
}

// Server implements the DaemonService.
type Server struct {
	cfg   Config
	start time.Time
	sem   chan struct{}
	mu    sync.Mutex // serializes WriteFiles so concurrent writers cannot interleave chowns
}

var _ sandboxdv1connect.DaemonServiceHandler = (*Server)(nil)

// New prepares directories and returns a server.
func New(cfg Config) (*Server, error) {
	for _, d := range []string{cfg.SessionDir, cfg.RunBase} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	if c := cfg.Proc.Credential; c != nil {
		if err := os.Chown(cfg.SessionDir, int(c.Uid), int(c.Gid)); err != nil {
			return nil, fmt.Errorf("chown session dir: %w", err)
		}
	}
	s := &Server{cfg: cfg, start: time.Now()}
	if cfg.MaxConcurrent > 0 {
		s.sem = make(chan struct{}, cfg.MaxConcurrent)
	}
	return s, nil
}

func (s *Server) acquire(ctx context.Context) (func(), error) {
	if s.sem == nil {
		return func() {}, nil
	}
	select {
	case s.sem <- struct{}{}:
		return func() { <-s.sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Run executes a request in a fresh directory, with pts Sandbox.run semantics.
func (s *Server) Run(ctx context.Context, req *connect.Request[sandboxdv1.RunRequest]) (*connect.Response[sandboxdv1.RunResponse], error) {
	release, err := s.acquire(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeCanceled, err)
	}
	defer release()
	m := req.Msg
	lim := LimitsFromProto(m.Limits)
	dir, err := os.MkdirTemp(s.cfg.RunBase, "run-")
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	defer os.RemoveAll(dir)
	if c := s.cfg.Proc.Credential; c != nil {
		if err := os.Chown(dir, int(c.Uid), int(c.Gid)); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
	}
	files := make(map[string][]byte, len(m.Files))
	for k, v := range m.Files {
		files[k] = []byte(v)
	}
	if _, err := proc.WriteFiles(dir, files, lim.MaxFileBytes, s.cfg.Proc.Credential); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	res, err := proc.Run(ctx, dir, m.Cmd, m.Stdin, lim, s.cfg.Proc)
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&sandboxdv1.RunResponse{Result: ResultToProto(res)}), nil
}

// Exec runs a command in the persistent session directory.
func (s *Server) Exec(ctx context.Context, req *connect.Request[sandboxdv1.ExecRequest]) (*connect.Response[sandboxdv1.ExecResponse], error) {
	release, err := s.acquire(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeCanceled, err)
	}
	defer release()
	m := req.Msg
	dir := s.cfg.SessionDir
	if m.Cwd != "" && m.Cwd != "." {
		if dir, err = proc.SafeJoin(s.cfg.SessionDir, m.Cwd); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
	}
	res, err := proc.Run(ctx, dir, m.Cmd, m.Stdin, LimitsFromProto(m.Limits), s.cfg.Proc)
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&sandboxdv1.ExecResponse{Result: ResultToProto(res)}), nil
}

// WriteFiles writes files into the session directory.
func (s *Server) WriteFiles(ctx context.Context, req *connect.Request[sandboxdv1.WriteFilesRequest]) (*connect.Response[sandboxdv1.WriteFilesResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var total int64
	for name, content := range req.Msg.Files {
		p, err := proc.SafeJoin(s.cfg.SessionDir, name)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%q: %w", name, err))
		}
		// Write relative to the resolved parent so no symlink is followed.
		rel, _ := relTo(s.cfg.SessionDir, p)
		n, err := proc.WriteFiles(s.cfg.SessionDir, map[string][]byte{rel: content}, 0, s.cfg.Proc.Credential)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		total += n
	}
	return connect.NewResponse(&sandboxdv1.WriteFilesResponse{BytesWritten: total}), nil
}

// ReadFile reads a file from the session directory, up to MaxBytes.
func (s *Server) ReadFile(ctx context.Context, req *connect.Request[sandboxdv1.ReadFileRequest]) (*connect.Response[sandboxdv1.ReadFileResponse], error) {
	p, err := proc.SafeJoin(s.cfg.SessionDir, req.Msg.Path)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	f, err := openNoFollow(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	defer f.Close()
	max := req.Msg.MaxBytes
	if max <= 0 {
		max = 1 << 20
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	trunc := int64(len(b)) > max
	if trunc {
		b = b[:max]
	}
	return connect.NewResponse(&sandboxdv1.ReadFileResponse{Content: b, Truncated: trunc}), nil
}

// Health reports readiness, version and capabilities.
func (s *Server) Health(ctx context.Context, _ *connect.Request[sandboxdv1.HealthRequest]) (*connect.Response[sandboxdv1.HealthResponse], error) {
	return connect.NewResponse(&sandboxdv1.HealthResponse{
		Version: Version, Capabilities: append(s.cfg.Proc.Capabilities(), s.cfg.ExtraCapabilities...),
		UptimeS: time.Since(s.start).Seconds(), SandboxId: s.cfg.SandboxID,
	}), nil
}

func toConnect(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return connect.NewError(connect.CodeDeadlineExceeded, err)
	}
	if errors.Is(err, sandbox.ErrBadPath) {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	return connect.NewError(connect.CodeInternal, err)
}
