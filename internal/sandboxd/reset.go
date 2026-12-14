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
	switch {
	case os.Getpid() == 1:
		out.Full = true
		out.Killed = int32(killAll(false))
	case s.cfg.PodPIDNamespace:
		// In a Kubernetes pod with a shared process namespace the pause
		// process is PID 1 and reaps orphans; everything else is ours.
		out.Full = true
		out.Killed = int32(killAll(true))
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

// killTargets returns the pids Reset kills: every visible pid except this
// process and, when keepInit is set, PID 1.
func killTargets(pids []int, self int, keepInit bool) []int {
	var out []int
	for _, pid := range pids {
		if pid == self || (keepInit && pid == 1) {
			continue
		}
		out = append(out, pid)
	}
	return out
}

// killAll SIGKILLs every process visible in /proc except this one (and PID 1
// when keepInit is set), then reaps zombies: as PID 1 sandboxd inherits
// orphans, and its own killed children need reaping in either case.
func killAll(keepInit bool) int {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	var pids []int
	for _, e := range ents {
		if pid, err := strconv.Atoi(e.Name()); err == nil {
			pids = append(pids, pid)
		}
	}
	n := 0
	for _, pid := range killTargets(pids, os.Getpid(), keepInit) {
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
