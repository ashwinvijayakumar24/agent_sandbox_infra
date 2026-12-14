package conformance_test

import (
	"os"
	"strconv"
	"testing"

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
