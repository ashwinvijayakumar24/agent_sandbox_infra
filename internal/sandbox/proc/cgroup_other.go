//go:build !linux

package proc

import (
	"errors"
	"syscall"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
)

type cgroup struct{}

func newCgroup(root string, _ sandbox.Limits) (*cgroup, error) {
	if root != "" {
		return nil, errors.New("cgroups are only supported on Linux")
	}
	return &cgroup{}, nil
}

func (c *cgroup) attach(*syscall.SysProcAttr) {}
func (c *cgroup) kill()                       {}
func (c *cgroup) close()                      {}
