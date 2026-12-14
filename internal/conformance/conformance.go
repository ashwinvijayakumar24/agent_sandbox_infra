// Package conformance is the behavior suite every executor must pass: the
// local executor, sandboxd over TCP, sandboxd in a container, in a gVisor pod
// and in a Firecracker VM. Portable checks always run. Checks for a specific
// protection run only when the executor claims it in Capabilities, so a
// missing protection is reported, never silently assumed.
package conformance

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
)

// Config describes the executor under test.
type Config struct {
	// Python is the interpreter path inside the sandbox.
	Python string
	// HostSecretEnv is an environment variable set in the test process that
	// must not be visible inside the sandbox.
	HostSecretEnv string
	// PodPidsLimit, when set, is a per-sandbox process limit enforced outside
	// sandboxd (the kubelet's podPidsLimit on Kubernetes). A fork loop with
	// no per-call limit must then be stopped below it.
	PodPidsLimit int
}

func str(s string) *string { return &s }

func run(t *testing.T, r sandbox.Runner, req sandbox.RunRequest) sandbox.RunResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := r.Run(ctx, req)
	if err != nil {
		t.Fatalf("run %v: %v", req.Cmd, err)
	}
	return res
}

func code(r sandbox.RunResult) int {
	if r.ExitCode == nil {
		return -1000
	}
	return *r.ExitCode
}

// Run executes the suite against r.
func Run(t *testing.T, r sandbox.Runner, cfg Config) {
	if cfg.Python == "" {
		cfg.Python = "python3"
	}
	caps := r.Capabilities()
	has := func(c string) bool { return slices.Contains(caps, c) }
	t.Logf("capabilities: %v", caps)

	t.Run("files_and_stdin", func(t *testing.T) {
		res := run(t, r, sandbox.RunRequest{
			Files: map[string]string{"pkg/a.txt": "hello"},
			Cmd:   []string{"/bin/sh", "-c", "cat pkg/a.txt; printf ' '; cat"},
			Stdin: str("world"),
		})
		if code(res) != 0 || res.Stdout != "hello world" {
			t.Fatalf("got %+v", res)
		}
	})

	t.Run("exit_code_and_stderr", func(t *testing.T) {
		res := run(t, r, sandbox.RunRequest{Cmd: []string{"/bin/sh", "-c", "echo bad >&2; exit 7"}})
		if code(res) != 7 || strings.TrimSpace(res.Stderr) != "bad" {
			t.Fatalf("got %+v", res)
		}
	})

	t.Run("python_grading", func(t *testing.T) {
		res := run(t, r, sandbox.RunRequest{
			Files: map[string]string{"solution.py": "def add(a, b):\n    return a + b\n"},
			Cmd:   []string{cfg.Python, "-B", "-c", "from solution import add\nassert add(2, 3) == 5\nprint('PASS')"},
		})
		if code(res) != 0 || strings.TrimSpace(res.Stdout) != "PASS" {
			t.Fatalf("got %+v", res)
		}
	})

	t.Run("wall_timeout_kills_group", func(t *testing.T) {
		start := time.Now()
		res := run(t, r, sandbox.RunRequest{
			Cmd:    []string{"/bin/sh", "-c", "sleep 60 & sleep 60"},
			Limits: sandbox.Limits{WallS: 1},
		})
		if !res.TimedOut || code(res) >= 0 {
			t.Fatalf("want timeout and signal exit, got %+v", res)
		}
		if el := time.Since(start); el > 10*time.Second {
			t.Fatalf("timeout took %v", el)
		}
		// The timeout must kill the whole process group, not only the
		// direct child: a background grandchild that survives would write
		// its marker 3 s later. Checked from inside the sandbox, because a
		// process ID means nothing on another machine or in another PID
		// namespace.
		marker := fmt.Sprintf("/tmp/asi-grandchild-%d", time.Now().UnixNano())
		res = run(t, r, sandbox.RunRequest{
			Cmd:    []string{"/bin/sh", "-c", "(sleep 3; echo alive > " + marker + ") & sleep 60"},
			Limits: sandbox.Limits{WallS: 1},
		})
		if !res.TimedOut {
			t.Fatalf("want timeout, got %+v", res)
		}
		time.Sleep(4 * time.Second)
		res = run(t, r, sandbox.RunRequest{Cmd: []string{"/bin/sh", "-c", "cat " + marker + " 2>/dev/null || echo gone"}, Limits: sandbox.Limits{WallS: 5}})
		if strings.TrimSpace(res.Stdout) != "gone" {
			t.Fatalf("a grandchild survived the group kill: %q", res.Stdout)
		}
	})

	t.Run("output_cap", func(t *testing.T) {
		res := run(t, r, sandbox.RunRequest{
			Cmd:    []string{"/bin/sh", "-c", "head -c 500000 /dev/zero | tr '\\0' x; head -c 500000 /dev/zero | tr '\\0' y >&2"},
			Limits: sandbox.Limits{MaxOutputBytes: 4096},
		})
		if len(res.Stdout) != 4096 || !res.StdoutTruncated || len(res.Stderr) != 4096 || !res.StderrTruncated {
			t.Fatalf("stdout %d %v stderr %d %v", len(res.Stdout), res.StdoutTruncated, len(res.Stderr), res.StderrTruncated)
		}
	})

	t.Run("rejects_escaping_paths", func(t *testing.T) {
		for _, p := range []string{"../x", "/etc/x", "a/../../x"} {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			_, err := r.Run(ctx, sandbox.RunRequest{Files: map[string]string{p: "x"}, Cmd: []string{"true"}})
			cancel()
			if err == nil {
				t.Errorf("path %q accepted", p)
			}
		}
	})

	t.Run("fresh_workdir", func(t *testing.T) {
		run(t, r, sandbox.RunRequest{Cmd: []string{"/bin/sh", "-c", "touch leftover"}})
		res := run(t, r, sandbox.RunRequest{Cmd: []string{"/bin/sh", "-c", "ls -A"}})
		if strings.Contains(res.Stdout, "leftover") {
			t.Fatalf("workdir reused: %q", res.Stdout)
		}
	})

	t.Run("clean_env", func(t *testing.T) {
		if cfg.HostSecretEnv == "" {
			t.Skip("no host secret configured")
		}
		res := run(t, r, sandbox.RunRequest{Cmd: []string{"/bin/sh", "-c", "env"}})
		if strings.Contains(res.Stdout, cfg.HostSecretEnv) {
			t.Fatalf("host environment visible: %s", cfg.HostSecretEnv)
		}
	})

	t.Run("cpu_limit", func(t *testing.T) {
		if !has("cpu_limit") {
			t.Skip("cpu_limit not claimed")
		}
		start := time.Now()
		res := run(t, r, sandbox.RunRequest{
			Cmd:    []string{cfg.Python, "-c", "while True: pass"},
			Limits: sandbox.Limits{WallS: 20, CPUS: 1},
		})
		if res.TimedOut || code(res) == 0 || time.Since(start) > 10*time.Second {
			t.Fatalf("cpu limit not enforced: %+v after %v", res, time.Since(start))
		}
	})

	t.Run("memory_limit", func(t *testing.T) {
		if !has("memory_limit") {
			t.Skip("memory_limit not claimed")
		}
		res := run(t, r, sandbox.RunRequest{
			Cmd:    []string{cfg.Python, "-c", "a = bytearray(1 << 30)\nprint('allocated')"},
			Limits: sandbox.Limits{WallS: 20, MemoryMB: 256},
		})
		if code(res) == 0 || strings.Contains(res.Stdout, "allocated") {
			t.Fatalf("1 GiB allocation succeeded under a 256 MB limit: %+v", res)
		}
	})

	t.Run("process_limit", func(t *testing.T) {
		if !has("process_limit") {
			t.Skip("process_limit not claimed")
		}
		res := run(t, r, sandbox.RunRequest{
			Cmd:    []string{cfg.Python, "-c", "import os\nn=0\ntry:\n    while True:\n        if os.fork() == 0:\n            import time; time.sleep(30); os._exit(0)\n        n += 1\nexcept OSError:\n    print('blocked', n)"},
			Limits: sandbox.Limits{WallS: 15, MaxProcs: 16},
		})
		if !strings.Contains(res.Stdout, "blocked") {
			t.Fatalf("fork loop was not blocked: %+v", res)
		}
	})

	t.Run("fs_write_isolation", func(t *testing.T) {
		if !has("fs_write_isolation") {
			t.Skip("fs_write_isolation not claimed")
		}
		res := run(t, r, sandbox.RunRequest{Cmd: []string{"/bin/sh", "-c", "for d in /etc /usr /root /; do touch $d/asi_probe 2>/dev/null && echo WROTE $d; done; true"}})
		if strings.Contains(res.Stdout, "WROTE") {
			t.Fatalf("write outside workdir succeeded: %q", res.Stdout)
		}
	})

	t.Run("no_network", func(t *testing.T) {
		if !has("no_network") {
			t.Skip("no_network not claimed")
		}
		res := run(t, r, sandbox.RunRequest{
			Cmd:    []string{cfg.Python, "-c", "import socket\ntry:\n    socket.create_connection(('1.1.1.1', 53), timeout=3)\n    print('CONNECTED')\nexcept OSError as e:\n    print('blocked', e)"},
			Limits: sandbox.Limits{WallS: 10},
		})
		if strings.Contains(res.Stdout, "CONNECTED") {
			t.Fatal("outbound connection succeeded")
		}
	})

	// Always checked: Kubernetes mounts a service-account token here unless
	// told not to, and with it sandboxed code could call the API server.
	t.Run("no_service_account_token", func(t *testing.T) {
		res := run(t, r, sandbox.RunRequest{Cmd: []string{"/bin/sh", "-c",
			"for f in /var/run/secrets/kubernetes.io/serviceaccount/token /run/secrets/kubernetes.io/serviceaccount/token; do " +
				"if cat $f >/dev/null 2>&1; then echo READ $f; fi; done; ls -d /var/run/secrets/kubernetes.io 2>/dev/null; true"}})
		if strings.Contains(res.Stdout, "READ") || strings.Contains(res.Stdout, "kubernetes.io") {
			t.Fatalf("service-account credentials visible: %q", res.Stdout)
		}
	})

	t.Run("pod_pids_limit", func(t *testing.T) {
		if cfg.PodPidsLimit <= 0 {
			t.Skip("no pod PID limit configured")
		}
		// Fork a bounded number of children past the limit, so a runtime
		// that does not enforce it ends the loop instead of wedging the
		// sandbox for the checks that follow.
		prog := fmt.Sprintf("import os, time\nn=0\ntry:\n    while n < %d:\n        if os.fork() == 0:\n            os.execv('/bin/sleep', ['sleep', '5'])\n        n += 1\n    print('notblocked', n)\nexcept OSError:\n    print('blocked', n)", cfg.PodPidsLimit+32)
		res := run(t, r, sandbox.RunRequest{Cmd: []string{cfg.Python, "-c", prog}, Limits: sandbox.Limits{WallS: 30}})
		var n int
		if _, err := fmt.Sscanf(res.Stdout, "blocked %d", &n); err != nil || n >= cfg.PodPidsLimit {
			t.Fatalf("fork loop not stopped below %d: stdout %q timed_out %v", cfg.PodPidsLimit, res.Stdout, res.TimedOut)
		}
		t.Logf("fork loop stopped after %d children", n)
		time.Sleep(6 * time.Second) // let the children exit before the next check
	})

	t.Run("concurrent_runs", func(t *testing.T) {
		const n = 16
		errs := make(chan error, n)
		for i := 0; i < n; i++ {
			go func(i int) {
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				defer cancel()
				res, err := r.Run(ctx, sandbox.RunRequest{
					Files: map[string]string{"id": fmt.Sprint(i)},
					Cmd:   []string{"/bin/sh", "-c", "sleep 0.2; cat id"},
				})
				if err == nil && res.Stdout != fmt.Sprint(i) {
					err = fmt.Errorf("run %d got %q", i, res.Stdout)
				}
				errs <- err
			}(i)
		}
		for i := 0; i < n; i++ {
			if err := <-errs; err != nil {
				t.Error(err)
			}
		}
	})
}

// SecretEnv sets a variable in the test process for the clean_env check.
func SecretEnv(t *testing.T) string {
	const k = "ASI_CONFORMANCE_HOST_SECRET"
	t.Setenv(k, "do-not-leak")
	_ = os.Getenv(k)
	return k
}
