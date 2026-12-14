//go:build linux

package proc

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
)

var cgSeq atomic.Int64

type cgroup struct {
	dir string
	fd  int
}

func newCgroup(root string, lim sandbox.Limits) (*cgroup, error) {
	if root == "" {
		return &cgroup{fd: -1}, nil
	}
	dir := filepath.Join(root, fmt.Sprintf("run-%d-%d", os.Getpid(), cgSeq.Add(1)))
	if err := os.Mkdir(dir, 0o755); err != nil {
		return nil, err
	}
	write := func(name, val string) error { return os.WriteFile(filepath.Join(dir, name), []byte(val), 0o644) }
	if err := write("memory.max", strconv.FormatInt(int64(lim.MemoryMB)<<20, 10)); err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	_ = write("memory.swap.max", "0")
	if err := write("pids.max", strconv.Itoa(lim.MaxProcs)); err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	fd, err := syscall.Open(dir, syscall.O_DIRECTORY|syscall.O_RDONLY, 0)
	if err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	return &cgroup{dir: dir, fd: fd}, nil
}

// attach makes the child start inside the cgroup (clone3 CLONE_INTO_CGROUP),
// so it cannot fork before the limits apply.
func (c *cgroup) attach(a *syscall.SysProcAttr) {
	if c.fd >= 0 {
		a.UseCgroupFD = true
		a.CgroupFD = c.fd
	}
}

func (c *cgroup) kill() {
	if c.dir != "" {
		_ = os.WriteFile(filepath.Join(c.dir, "cgroup.kill"), []byte("1"), 0o644)
	}
}

func (c *cgroup) close() {
	if c.fd >= 0 {
		_ = syscall.Close(c.fd)
	}
	if c.dir == "" {
		return
	}
	// The kernel removes the cgroup only once it is empty; killed processes
	// take a moment to exit.
	for i := 0; i < 50; i++ {
		if err := os.Remove(c.dir); err == nil || os.IsNotExist(err) {
			return
		}
		c.kill()
		time.Sleep(20 * time.Millisecond)
	}
}
