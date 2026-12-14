package conformance

import (
	"testing"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox/local"
)

func TestLocal(t *testing.T) {
	Run(t, local.New("", 0), Config{HostSecretEnv: SecretEnv(t)})
}
