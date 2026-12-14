package sandboxd

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"connectrpc.com/connect"

	sandboxdv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1"
)

// Reset implements DaemonService. It takes every concurrency slot first, so
// no call is running while the sandbox is wiped.
func (s *Server) Reset(ctx context.Context, _ *connect.Request[sandboxdv1.ResetRequest]) (*connect.Response[sandboxdv1.ResetResponse], error) {
	start := time.Now()
	if s.sem != nil {
		for i := 0; i < cap(s.sem); i++ {
			select {
			case s.sem <- struct{}{}:
			case <-ctx.Done():
				for ; i > 0; i-- {
					<-s.sem
				}
				return nil, toConnect(ctx.Err())
			}
		}
		defer func() {
			for i := 0; i < cap(s.sem); i++ {
				<-s.sem
			}
		}()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := &sandboxdv1.ResetResponse{}
	// Only as init of its own PID namespace (a container or VM) can sandboxd
	// kill "everything else" safely; on a shared host that would kill the
	// user's other processes.
	if os.Getpid() == 1 {
		out.Full = true
		out.Killed = int32(killAllButSelf())
	}
	for _, d := range []string{s.cfg.SessionDir, s.cfg.RunBase} {
		n, err := emptyDir(d)
		out.Removed += int32(n)
		if err != nil {
			return nil, toConnect(err)
		}
	}
	out.WallS = time.Since(start).Seconds()
	return connect.NewResponse(out), nil
}

// killAllButSelf SIGKILLs every process visible in /proc except this one,
// then reaps zombies (as PID 1, sandboxd inherits orphans).
func killAllButSelf() int {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	n := 0
	self := os.Getpid()
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		if syscall.Kill(pid, syscall.SIGKILL) == nil {
			n++
		}
	}
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &ws, syscall.WNOHANG, nil)
		if pid <= 0 || err != nil {
			break
		}
	}
	return n
}

// emptyDir removes everything inside dir but keeps dir itself (and its
// ownership, which WriteFiles relies on).
func emptyDir(dir string) (int, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, os.MkdirAll(dir, 0o755)
		}
		return 0, err
	}
	for _, e := range ents {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return 0, err
		}
	}
	return len(ents), nil
}
