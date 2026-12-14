package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect"

	sandboxv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandbox/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandbox/v1/sandboxv1connect"
	sandboxdv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/metrics"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

// SandboxServer implements SandboxService over the store and sandboxd.
type SandboxServer struct {
	S *store.Store
	// DefaultPool is used when a request names none.
	DefaultPool string
	// ReuseIdle is how long a key-reserved sandbox waits for its next call.
	ReuseIdle time.Duration

	mu     sync.Mutex
	caps   map[string]capsEntry
	queues map[string]*claimQueue
}

type capsEntry struct {
	caps []string
	at   time.Time
}

var _ sandboxv1connect.SandboxServiceHandler = (*SandboxServer)(nil)

func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func (s *SandboxServer) pool(p string) string {
	if p != "" {
		return p
	}
	if s.DefaultPool != "" {
		return s.DefaultPool
	}
	return "default"
}

// scopedKey puts a reuse key in its tenant's namespace, so tenants that
// choose the same key string never share a sandbox.
func scopedKey(tenant, key string) string {
	if key == "" {
		return ""
	}
	return tenant + "/" + key
}

// queue returns the claim queue for a pool.
func (s *SandboxServer) queue(pool string) *claimQueue {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.queues == nil {
		s.queues = map[string]*claimQueue{}
	}
	q, ok := s.queues[pool]
	if !ok {
		q = newClaimQueue(s.S, pool)
		s.queues[pool] = q
	}
	return q
}

// claim waits in the pool's queue for a warm sandbox.
func (s *SandboxServer) claim(ctx context.Context, tenant, pool, reuseKey string, ttl, timeout time.Duration) (store.Session, time.Duration, error) {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	start := time.Now()
	sess, err := s.queue(pool).claim(ctx, tenant, reuseKey, ttl, timeout)
	waited := time.Since(start)
	if errors.Is(err, store.ErrNoSandbox) {
		metrics.SessionClaimTimeouts.Inc()
		return sess, waited, connect.NewError(connect.CodeResourceExhausted, errors.New("no warm sandbox within the claim timeout"))
	}
	if err != nil {
		return sess, waited, err
	}
	metrics.SessionClaimSeconds.Observe(waited.Seconds())
	return sess, waited, nil
}

// transient reports whether an error from sandboxd means the sandbox
// itself failed (so the call may be retried on another sandbox), as
// opposed to a bad request.
func transient(err error) bool {
	switch connect.CodeOf(err) {
	case connect.CodeUnavailable, connect.CodeUnknown, connect.CodeInternal, connect.CodeAborted:
		return true
	}
	return false
}

// RunOnce implements SandboxService.
func (s *SandboxServer) RunOnce(ctx context.Context, req *connect.Request[sandboxv1.RunOnceRequest]) (*connect.Response[sandboxv1.RunOnceResponse], error) {
	m := req.Msg
	if m.Run == nil || len(m.Run.Cmd) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("run.cmd is required"))
	}
	wall := 30.0
	if m.Run.Limits != nil && m.Run.Limits.WallS > 0 {
		wall = m.Run.Limits.WallS
	}
	ttl := time.Duration((wall + 60) * float64(time.Second))
	start := time.Now()
	var lastErr error
	key := scopedKey(m.Tenant, m.ReuseKey)
	for try := 0; try < 2; try++ {
		sess, waited, err := s.claim(ctx, m.Tenant, s.pool(m.Pool), key, ttl, time.Duration(m.ClaimTimeoutS*float64(time.Second)))
		if err != nil {
			return nil, err
		}
		r, err := sandboxd.NewRunner(sess.Endpoint)
		if err != nil {
			_ = s.S.CloseSession(context.Background(), sess.ID, "", 0, 0)
			return nil, err
		}
		res, err := r.C.Run(ctx, connect.NewRequest(m.Run))
		keep := false
		if err == nil && m.ReuseKey != "" && m.ReuseMax > 0 {
			_, rerr := r.C.Reset(ctx, connect.NewRequest(&sandboxdv1.ResetRequest{}))
			keep = rerr == nil
		}
		_ = r.Close()
		if keep {
			_ = s.S.CloseSession(context.Background(), sess.ID, key, int(m.ReuseMax), s.reuseIdle())
		} else {
			_ = s.S.CloseSession(context.Background(), sess.ID, "", 0, 0)
		}
		s.queue(s.pool(m.Pool)).wake()
		if err == nil {
			out := "fresh"
			if sess.Reused {
				out = "reused"
			}
			metrics.RunOnceTotal.WithLabelValues(out).Inc()
			metrics.RunOnceSeconds.Observe(time.Since(start).Seconds())
			return connect.NewResponse(&sandboxv1.RunOnceResponse{Result: res.Msg.Result, ClaimWaitS: waited.Seconds(), SandboxId: sess.SandboxID}), nil
		}
		lastErr = err
		if !transient(err) || ctx.Err() != nil {
			break
		}
		metrics.RunOnceTotal.WithLabelValues("retried").Inc()
	}
	metrics.RunOnceTotal.WithLabelValues("failed").Inc()
	return nil, lastErr
}

func (s *SandboxServer) reuseIdle() time.Duration {
	if s.ReuseIdle > 0 {
		return s.ReuseIdle
	}
	return 30 * time.Second
}

// CreateSession implements SandboxService.
func (s *SandboxServer) CreateSession(ctx context.Context, req *connect.Request[sandboxv1.CreateSessionRequest]) (*connect.Response[sandboxv1.CreateSessionResponse], error) {
	ttl := time.Duration(req.Msg.TtlS * float64(time.Second))
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	sess, waited, err := s.claim(ctx, req.Msg.Tenant, s.pool(req.Msg.Pool), "", ttl, time.Duration(req.Msg.ClaimTimeoutS*float64(time.Second)))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sandboxv1.CreateSessionResponse{SessionId: sess.ID, SandboxId: sess.SandboxID, ClaimWaitS: waited.Seconds()}), nil
}

// session returns a runner for an open session, extending its TTL.
func (s *SandboxServer) session(ctx context.Context, id string) (*sandboxd.Runner, error) {
	ep, err := s.S.TouchSession(ctx, id)
	if errors.Is(err, store.ErrSessionGone) {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	return sandboxd.NewRunner(ep)
}

// Exec implements SandboxService.
func (s *SandboxServer) Exec(ctx context.Context, req *connect.Request[sandboxv1.ExecRequest]) (*connect.Response[sandboxv1.ExecResponse], error) {
	r, err := s.session(ctx, req.Msg.SessionId)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	if req.Msg.Exec == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("exec is required"))
	}
	res, err := r.C.Exec(ctx, connect.NewRequest(req.Msg.Exec))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sandboxv1.ExecResponse{Result: res.Msg.Result}), nil
}

// WriteFiles implements SandboxService.
func (s *SandboxServer) WriteFiles(ctx context.Context, req *connect.Request[sandboxv1.WriteFilesRequest]) (*connect.Response[sandboxv1.WriteFilesResponse], error) {
	r, err := s.session(ctx, req.Msg.SessionId)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	res, err := r.C.WriteFiles(ctx, connect.NewRequest(&sandboxdv1.WriteFilesRequest{Files: req.Msg.Files}))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sandboxv1.WriteFilesResponse{BytesWritten: res.Msg.BytesWritten}), nil
}

// ReadFile implements SandboxService.
func (s *SandboxServer) ReadFile(ctx context.Context, req *connect.Request[sandboxv1.ReadFileRequest]) (*connect.Response[sandboxv1.ReadFileResponse], error) {
	r, err := s.session(ctx, req.Msg.SessionId)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	res, err := r.C.ReadFile(ctx, connect.NewRequest(&sandboxdv1.ReadFileRequest{Path: req.Msg.Path, MaxBytes: req.Msg.MaxBytes}))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sandboxv1.ReadFileResponse{Content: res.Msg.Content, Truncated: res.Msg.Truncated}), nil
}

// CloseSession implements SandboxService.
func (s *SandboxServer) CloseSession(ctx context.Context, req *connect.Request[sandboxv1.CloseSessionRequest]) (*connect.Response[sandboxv1.CloseSessionResponse], error) {
	if err := s.S.CloseSession(ctx, req.Msg.SessionId, "", 0, 0); err != nil {
		return nil, err
	}
	return connect.NewResponse(&sandboxv1.CloseSessionResponse{}), nil
}

// Capabilities implements SandboxService. It asks one warm sandbox's
// sandboxd without claiming it, and caches the answer for a minute.
func (s *SandboxServer) Capabilities(ctx context.Context, req *connect.Request[sandboxv1.CapabilitiesRequest]) (*connect.Response[sandboxv1.CapabilitiesResponse], error) {
	pool := s.pool(req.Msg.Pool)
	s.mu.Lock()
	if e, ok := s.caps[pool]; ok && time.Since(e.at) < time.Minute {
		s.mu.Unlock()
		return connect.NewResponse(&sandboxv1.CapabilitiesResponse{Capabilities: e.caps}), nil
	}
	s.mu.Unlock()
	ep, err := s.S.AnyWarmEndpoint(ctx, pool)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	r, err := sandboxd.NewRunner(ep)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	h, err := r.C.Health(ctx, connect.NewRequest(&sandboxdv1.HealthRequest{}))
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.caps == nil {
		s.caps = map[string]capsEntry{}
	}
	s.caps[pool] = capsEntry{caps: h.Msg.Capabilities, at: time.Now()}
	s.mu.Unlock()
	return connect.NewResponse(&sandboxv1.CapabilitiesResponse{Capabilities: h.Msg.Capabilities}), nil
}
