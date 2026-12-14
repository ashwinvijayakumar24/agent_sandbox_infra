package backend

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Process runs each sandbox as a local sandboxd child process. It isolates
// nothing; it exists to exercise the control plane at scale (in CI, and on
// PACE to measure scheduler capacity without VM costs) with the same claim
// path as the real backends.
type Process struct {
	Sandboxd string // path to the sandboxd binary
	BaseDir  string // per-sandbox directories go here
	// Advertise is the host workers use to reach this node ("127.0.0.1"
	// when everything is on one machine).
	Advertise string

	mu    sync.Mutex
	procs map[string]*exec.Cmd
}

// NewProcess returns a process backend.
func NewProcess(sandboxdPath, baseDir, advertise string) *Process {
	return &Process{Sandboxd: sandboxdPath, BaseDir: baseDir, Advertise: advertise, procs: map[string]*exec.Cmd{}}
}

// Name implements Backend.
func (p *Process) Name() string { return "process" }

// Create starts sandboxd on an ephemeral port and waits for its ready line.
func (p *Process) Create(ctx context.Context, id string) (string, error) {
	dir := filepath.Join(p.BaseDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	cmd := exec.Command(p.Sandboxd, "--listen", "tcp://"+p.Advertise+":0", "--session-dir", filepath.Join(dir, "work"),
		"--run-base", filepath.Join(dir, "runs"), "--user", "", "--cgroup-root", "off", "--id", id)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stderr = nil
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	ready := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			if f := strings.Fields(sc.Text()); len(f) == 2 && f[0] == "SANDBOXD_READY" {
				ready <- f[1]
				break
			}
		}
		close(ready)
		_, _ = bufio.NewReader(out).WriteTo(discard{}) // keep draining so the child never blocks
	}()
	var ep string
	select {
	case ep = <-ready:
	case <-ctx.Done():
	case <-time.After(30 * time.Second):
	}
	if ep == "" {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("process backend: sandboxd %s did not become ready", id)
	}
	p.mu.Lock()
	p.procs[id] = cmd
	p.mu.Unlock()
	go func() { _ = cmd.Wait() }() // reap; List notices the exit
	return ep, nil
}

type discard struct{}

func (discard) Write(b []byte) (int, error) { return len(b), nil }

// Destroy kills the sandbox's process group and removes its directory.
func (p *Process) Destroy(ctx context.Context, id string) error {
	p.mu.Lock()
	cmd := p.procs[id]
	delete(p.procs, id)
	p.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	return os.RemoveAll(filepath.Join(p.BaseDir, id))
}

// List returns sandboxes whose process is still alive.
func (p *Process) List(ctx context.Context) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var ids []string
	for id, cmd := range p.procs {
		if cmd.ProcessState == nil && syscall.Kill(cmd.Process.Pid, 0) == nil {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
