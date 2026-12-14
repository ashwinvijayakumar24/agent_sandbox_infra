// Package proc runs one command under limits. Both the local executor and
// sandboxd use it, so a behavior difference between them can only come from
// Options, never from two copies of the logic.
package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
)

// Options says how strongly to confine the process.
type Options struct {
	// Credential, if set, runs the command as that user (requires root).
	Credential *syscall.Credential
	// CgroupRoot, if set on Linux, puts each run in a fresh cgroup v2 child of
	// this directory with memory.max and pids.max, and kills the whole cgroup
	// at the end, which also catches processes that escaped the group with
	// setsid.
	CgroupRoot string
	// Path is the PATH given to the command.
	Path string
}

// Capabilities lists what these options enforce on this OS.
func (o Options) Capabilities() []string {
	caps := []string{"wall_timeout", "cpu_limit", "file_size_limit", "clean_env", "fresh_workdir", "output_cap"}
	if runtime.GOOS == "linux" {
		caps = append(caps, "memory_limit")
		if o.CgroupRoot != "" {
			caps = append(caps, "process_limit")
		}
	}
	if o.Credential != nil {
		caps = append(caps, "fs_write_isolation")
	}
	return caps
}

// WriteFiles writes files under dir, rejecting names that escape it.
func WriteFiles(dir string, files map[string][]byte, maxFile int64, cred *syscall.Credential) (int64, error) {
	var n int64
	for name, content := range files {
		rel, err := sandbox.CleanRelPath(name)
		if err != nil {
			return n, fmt.Errorf("%q: %w", name, err)
		}
		if maxFile > 0 && int64(len(content)) > maxFile {
			return n, fmt.Errorf("%q exceeds max_file_bytes", name)
		}
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return n, err
		}
		// Refuse to write through a symlink the sandboxed code may have planted.
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return n, fmt.Errorf("%q: %w", name, sandbox.ErrBadPath)
		}
		if err := os.WriteFile(p, content, 0o644); err != nil {
			return n, err
		}
		if cred != nil {
			if err := chownTree(dir, p, cred); err != nil {
				return n, err
			}
		}
		n += int64(len(content))
	}
	return n, nil
}

// chownTree hands p and its parent directories up to (not including) root
// to the sandbox user.
func chownTree(root, p string, cred *syscall.Credential) error {
	for q := p; q != root && strings.HasPrefix(q, root); q = filepath.Dir(q) {
		if err := os.Lchown(q, int(cred.Uid), int(cred.Gid)); err != nil {
			return err
		}
	}
	return nil
}

// ulimitWrapper applies per-process limits with the shell's ulimit and then
// execs the real command, so the limits apply before untrusted code runs.
// RLIMIT_NPROC is not used: it counts all of a user's processes, so on a
// shared machine it breaks unrelated work. Cgroups limit processes instead.
func ulimitWrapper(l sandbox.Limits) []string {
	parts := []string{
		fmt.Sprintf("ulimit -t %d", int(l.CPUS+0.999)),
		fmt.Sprintf("ulimit -n %d", l.MaxOpenFiles),
		fmt.Sprintf("ulimit -f %d", (l.MaxFileBytes+511)/512),
	}
	if runtime.GOOS == "linux" {
		parts = append(parts, fmt.Sprintf("ulimit -v %d", l.MemoryMB*1024))
	}
	script := strings.Join(parts, " 2>/dev/null; ") + ` 2>/dev/null; exec "$@"`
	return []string{"/bin/sh", "-c", script, "asi-sh"}
}

// Run executes cmd in dir under the limits and returns its result. A command
// that cannot start yields a result with a nil ExitCode, not an error; errors
// are reserved for failures of the executor itself.
func Run(ctx context.Context, dir string, cmdv []string, stdin *string, lim sandbox.Limits, opt Options) (sandbox.RunResult, error) {
	if len(cmdv) == 0 {
		return sandbox.RunResult{}, errors.New("proc: empty command")
	}
	lim = lim.WithDefaults()
	argv := append(ulimitWrapper(lim), cmdv...)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	path := opt.Path
	if path == "" {
		path = "/usr/local/bin:/usr/bin:/bin:/opt/homebrew/bin"
	}
	cmd.Env = []string{
		"PATH=" + path, "HOME=" + dir, "TMPDIR=" + dir, "LANG=C.UTF-8",
		"PYTHONDONTWRITEBYTECODE=1", "PYTHONHASHSEED=0",
	}
	if !lim.Network {
		// Defense in depth, as in the RL repo's LocalSandbox: proxy-aware
		// clients get a dead proxy (port 9 refuses connections). The real
		// guarantee is a sandbox with no network interface (no_network).
		for _, k := range []string{"http_proxy", "https_proxy", "all_proxy", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
			cmd.Env = append(cmd.Env, k+"=http://127.0.0.1:9")
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Credential: opt.Credential}
	cg, err := newCgroup(opt.CgroupRoot, lim)
	if err != nil {
		return sandbox.RunResult{}, fmt.Errorf("proc: cgroup: %w", err)
	}
	defer cg.close()
	cg.attach(cmd.SysProcAttr)

	stdout := sandbox.NewCapBuffer(lim.MaxOutputBytes)
	stderr := sandbox.NewCapBuffer(lim.MaxOutputBytes)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if stdin != nil {
		cmd.Stdin = strings.NewReader(*stdin)
	}

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return sandbox.RunResult{Stderr: err.Error(), WallS: time.Since(start).Seconds()}, nil
	}
	pgid := cmd.Process.Pid
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	killAll := func() {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		cg.kill()
	}

	timer := time.NewTimer(time.Duration(lim.WallS * float64(time.Second)))
	defer timer.Stop()
	timedOut := false
	select {
	case <-done:
	case <-timer.C:
		timedOut = true
		killAll()
		<-done
	case <-ctx.Done():
		killAll()
		<-done
		return sandbox.RunResult{}, ctx.Err()
	}
	killAll() // anything the command left running
	wall := time.Since(start).Seconds()
	return sandbox.RunResult{
		ExitCode:        exitCode(cmd),
		TimedOut:        timedOut,
		Stdout:          string(stdout.Bytes()),
		Stderr:          string(stderr.Bytes()),
		WallS:           wall,
		StdoutTruncated: stdout.Truncated(),
		StderrTruncated: stderr.Truncated(),
	}, nil
}

func exitCode(cmd *exec.Cmd) *int {
	st := cmd.ProcessState
	if st == nil {
		return nil
	}
	if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		c := -int(ws.Signal())
		return &c
	}
	c := st.ExitCode()
	return &c
}

// SafeJoin joins rel onto root and verifies that the result, after resolving
// any symlinks in the existing part of the path, is still inside root. It
// guards session directories, where earlier sandboxed commands may have
// planted symlinks pointing outside.
func SafeJoin(root, rel string) (string, error) {
	c, err := sandbox.CleanRelPath(rel)
	if err != nil {
		return "", err
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	p := filepath.Join(rootReal, filepath.FromSlash(c))
	// Resolve the longest existing prefix.
	probe := p
	for {
		if _, err := os.Lstat(probe); err == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}
	real, err := filepath.EvalSymlinks(probe)
	if err != nil {
		return "", err
	}
	if real != rootReal && !strings.HasPrefix(real, rootReal+string(filepath.Separator)) {
		return "", sandbox.ErrBadPath
	}
	return filepath.Join(real, strings.TrimPrefix(p, probe)), nil
}
