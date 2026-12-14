package sandboxd

import (
	"context"
	"sync"

	"connectrpc.com/connect"

	sandboxdv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1/sandboxdv1connect"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
)

// Runner adapts a sandboxd client to sandbox.Runner, so anything that runs on
// the local executor (replay, conformance tests) runs against sandboxd too.
type Runner struct {
	C     sandboxdv1connect.DaemonServiceClient
	close func()
	once  sync.Once
	caps  []string
}

// NewRunner dials addr lazily.
func NewRunner(addr string) (*Runner, error) {
	c, closeIdle, err := newClient(addr)
	if err != nil {
		return nil, err
	}
	return &Runner{C: c, close: closeIdle}, nil
}

// Run sends one request.
func (r *Runner) Run(ctx context.Context, req sandbox.RunRequest) (sandbox.RunResult, error) {
	resp, err := r.C.Run(ctx, connect.NewRequest(&sandboxdv1.RunRequest{
		Files: req.Files, Cmd: req.Cmd, Stdin: req.Stdin, Limits: LimitsToProto(req.Limits.WithDefaults()),
	}))
	if err != nil {
		return sandbox.RunResult{}, err
	}
	return ResultFromProto(resp.Msg.Result), nil
}

// Capabilities asks the daemon once.
func (r *Runner) Capabilities() []string {
	r.once.Do(func() {
		resp, err := r.C.Health(context.Background(), connect.NewRequest(&sandboxdv1.HealthRequest{}))
		if err == nil {
			r.caps = resp.Msg.Capabilities
		}
	})
	return r.caps
}

// Close drops the runner's idle connections.
func (r *Runner) Close() error {
	if r.close != nil {
		r.close()
	}
	return nil
}
