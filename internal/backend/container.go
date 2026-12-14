package backend

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Container runs each sandbox as a Docker or rootless Podman container from
// the sandbox image. Both CLIs accept the same flags used here.
type Container struct {
	CLI       string // "docker" or "podman"
	Image     string
	Agent     string // label value so List only sees this agent's containers
	Advertise string // host workers use to reach published ports
	MemoryMB  int
	CPUs      float64
	PidsLimit int
	ExtraArgs []string
}

// Name implements Backend.
func (c *Container) Name() string { return c.CLI }

func (c *Container) run(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, c.CLI, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", c.CLI, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// Create starts a container publishing sandboxd's port on an ephemeral host
// port and waits until Health answers.
func (c *Container) Create(ctx context.Context, id string) (string, error) {
	args := []string{"run", "-d", "--name", "asi-" + id, "--label", "asi.agent=" + c.Agent,
		"-p", c.Advertise + "::7000", "--env", "ASI_SANDBOX_ID=" + id}
	if c.MemoryMB > 0 {
		args = append(args, "--memory", fmt.Sprintf("%dm", c.MemoryMB))
	}
	if c.CPUs > 0 {
		args = append(args, "--cpus", fmt.Sprint(c.CPUs))
	}
	if c.PidsLimit > 0 {
		args = append(args, "--pids-limit", fmt.Sprint(c.PidsLimit))
	}
	args = append(args, c.ExtraArgs...)
	args = append(args, c.Image, "--id", id)
	if _, err := c.run(ctx, args...); err != nil {
		_ = c.Destroy(context.Background(), id)
		return "", err
	}
	port, err := c.run(ctx, "port", "asi-"+id, "7000/tcp")
	if err != nil {
		_ = c.Destroy(context.Background(), id)
		return "", err
	}
	// "127.0.0.1:49153" (possibly several lines for IPv4 and IPv6).
	hp := strings.Fields(port)[0]
	ep := "tcp://" + hp
	hctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := WaitHealthy(hctx, ep); err != nil {
		_ = c.Destroy(context.Background(), id)
		return "", err
	}
	return ep, nil
}

// Destroy removes the container.
func (c *Container) Destroy(ctx context.Context, id string) error {
	_, err := c.run(ctx, "rm", "-f", "asi-"+id)
	if err != nil && strings.Contains(err.Error(), "No such container") {
		return nil
	}
	return err
}

// List returns the ids of this agent's running containers.
func (c *Container) List(ctx context.Context) ([]string, error) {
	out, err := c.run(ctx, "ps", "--filter", "label=asi.agent="+c.Agent, "--format", "{{.Names}}")
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, n := range strings.Fields(out) {
		ids = append(ids, strings.TrimPrefix(n, "asi-"))
	}
	return ids, nil
}
