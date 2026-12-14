package poolctl

import (
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"

	v1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/api/k8s/v1alpha1"
)

// NewScheme returns a scheme with the built-in and SandboxPool types.
func NewScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(s)
	_ = v1.AddToScheme(s)
	return s
}
