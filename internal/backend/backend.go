// Package backend is the one interface between the control plane and
// sandbox capacity. A backend only creates, lists and destroys sandboxes;
// all work bookkeeping stays in Postgres (docs/PLAN.md section 2.1).
package backend

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"

	sandboxdv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
)

// Backend creates and destroys sandboxes on one node (or one cluster).
type Backend interface {
	// Name identifies the backend in rows and metrics: process, docker,
	// podman, firecracker, kubernetes.
	Name() string
	// Create starts sandbox id and returns its sandboxd endpoint once Health
	// answers. It must clean up after itself if it fails.
	Create(ctx context.Context, id string) (endpoint string, err error)
	// Destroy removes sandbox id. Destroying a missing sandbox is not an error.
	Destroy(ctx context.Context, id string) error
	// List returns the ids of the sandboxes this backend instance owns.
	List(ctx context.Context) ([]string, error)
}

// WaitHealthy polls sandboxd's Health until it answers or ctx ends.
func WaitHealthy(ctx context.Context, endpoint string) error {
	c, err := sandboxd.NewClient(endpoint)
	if err != nil {
		return err
	}
	delay := 5 * time.Millisecond
	for {
		hctx, cancel := context.WithTimeout(ctx, time.Second)
		_, err := c.Health(hctx, connect.NewRequest(&sandboxdv1.HealthRequest{}))
		cancel()
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("sandboxd at %s not healthy: %w (last error: %v)", endpoint, ctx.Err(), err)
		case <-time.After(delay):
		}
		if delay < 200*time.Millisecond {
			delay *= 2
		}
	}
}
