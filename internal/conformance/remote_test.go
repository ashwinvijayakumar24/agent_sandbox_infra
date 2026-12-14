package conformance_test

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"

	sandboxdv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/conformance"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
)

// TestRemote runs the suite against a running sandboxd, for example one in a
// container, VM or pod:
//
//	ASI_CONFORMANCE_ADDR=tcp://127.0.0.1:17000 go test ./internal/conformance -run TestRemote -v
//
// ASI_CONFORMANCE_POD_PIDS_LIMIT=N also checks an outside process limit
// (the kubelet's podPidsLimit on Kubernetes).
func TestRemote(t *testing.T) {
	addr := os.Getenv("ASI_CONFORMANCE_ADDR")
	if addr == "" {
		t.Skip("ASI_CONFORMANCE_ADDR not set")
	}
	r, err := sandboxd.NewRunner(addr)
	if err != nil {
		t.Fatal(err)
	}
	pids, _ := strconv.Atoi(os.Getenv("ASI_CONFORMANCE_POD_PIDS_LIMIT"))
	conformance.Run(t, r, conformance.Config{Python: os.Getenv("ASI_CONFORMANCE_PYTHON"), HostSecretEnv: conformance.SecretEnv(t), PodPidsLimit: pids})
}

// TestRemoteResetKillsStrays checks the in-run reuse reset against a
// sandboxd that is its container's init process: a process that escaped its
// command's process group (setsid) must not survive a Reset, and files
// must be gone.
//
//	ASI_CONFORMANCE_ADDR=tcp://127.0.0.1:17000 go test ./internal/conformance -run TestRemoteReset -v
func TestRemoteResetKillsStrays(t *testing.T) {
	addr := os.Getenv("ASI_CONFORMANCE_ADDR")
	if addr == "" {
		t.Skip("ASI_CONFORMANCE_ADDR not set")
	}
	r, err := sandboxd.NewRunner(addr)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ex, err := r.C.Exec(ctx, connect.NewRequest(&sandboxdv1.ExecRequest{Cmd: []string{"/bin/sh", "-c",
		"echo left > leftover.txt; setsid sh -c 'sleep 600' > /dev/null 2>&1 < /dev/null & sleep 0.2; pgrep -c sleep"}}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(ex.Msg.Result.GetStdout())) == "0" {
		t.Skip("could not start a stray process (no pgrep?)")
	}
	res, err := r.C.Reset(ctx, connect.NewRequest(&sandboxdv1.ResetRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Msg.Full {
		t.Skip("sandboxd is not PID 1 here; stray processes cannot be killed")
	}
	if res.Msg.Killed < 1 {
		t.Fatalf("reset killed %d processes, want the stray sleep", res.Msg.Killed)
	}
	after, err := r.C.Exec(ctx, connect.NewRequest(&sandboxdv1.ExecRequest{Cmd: []string{"/bin/sh", "-c",
		"ls; ps -eo comm 2>/dev/null | grep -c '^sleep' || true"}}))
	if err != nil {
		t.Fatal(err)
	}
	out := string(after.Msg.Result.GetStdout())
	if strings.Contains(out, "leftover.txt") {
		t.Fatalf("file survived reset: %q", out)
	}
	t.Logf("reset: killed=%d removed=%d wall=%.3fs; after: %q", res.Msg.Killed, res.Msg.Removed, res.Msg.WallS, out)
}
