package kube

import (
	"context"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/api/k8s/v1alpha1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/backend"
)

// claimGVK is the claim type of kubernetes-sigs/agent-sandbox v1.0.x. It is
// used unstructured so this module does not depend on that project.
var claimGVK = schema.GroupVersionKind{Group: "extensions.agents.x-k8s.io", Version: "v1beta1", Kind: "SandboxClaim"}

// AgentSandbox takes sandboxes from a SandboxWarmPool of the upstream Agent
// Sandbox project instead of this project's SandboxPool. It exists for the
// comparison in docs/PLAN.md section 3.3 (arm 10): everything above the backend
// stays the same, so a difference between the two is the claim path and the
// pool controller behind it.
type AgentSandbox struct {
	Client    client.Client // uncached
	Namespace string
	WarmPool  string
	Agent     string // label value identifying this node agent
	Port      int
	Poll      time.Duration // how often Create reads the claim (default 25 ms)
	Healthy   func(ctx context.Context, endpoint string) error
}

// Name implements backend.Backend.
func (b *AgentSandbox) Name() string { return "agent-sandbox" }

func (b *AgentSandbox) claim(id string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(claimGVK)
	u.SetNamespace(b.Namespace)
	u.SetName(id)
	return u
}

// Create makes a SandboxClaim named id and waits until its controller has
// bound a ready sandbox to it.
func (b *AgentSandbox) Create(ctx context.Context, id string) (string, error) {
	c := b.claim(id)
	c.SetLabels(map[string]string{v1.LabelAgent: b.Agent})
	c.Object["spec"] = map[string]any{
		"warmPoolRef": map[string]any{"name": b.WarmPool},
		"lifecycle":   map[string]any{"shutdownPolicy": "Delete"},
	}
	if err := b.Client.Create(ctx, c); err != nil {
		return "", err
	}
	ep, err := b.wait(ctx, id)
	if err != nil {
		dctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = b.Destroy(dctx, id)
		return "", err
	}
	return ep, nil
}

// maxPoll caps the growing delay between reads of a pending claim. A fixed
// 25 ms poll made about 200 reads per claim when the warm pool ran dry.
const maxPoll = 500 * time.Millisecond

func (b *AgentSandbox) wait(ctx context.Context, id string) (string, error) {
	poll := b.Poll
	if poll <= 0 {
		poll = 25 * time.Millisecond
	}
	port := b.Port
	if port <= 0 {
		port = 7000
	}
	for ; ; poll = min(poll*3/2, maxPoll) {
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("claim %s: %w: %v", id, ErrNoWarmPod, ctx.Err())
		case <-time.After(poll):
		}
		c := b.claim(id)
		if err := b.Client.Get(ctx, client.ObjectKeyFromObject(c), c); err != nil {
			return "", err
		}
		ip, ready := claimReady(c)
		if !ready {
			continue
		}
		ep := fmt.Sprintf("tcp://%s:%d", ip, port)
		if b.Healthy != nil {
			return ep, b.Healthy(ctx, ep)
		}
		hctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return ep, backend.WaitHealthy(hctx, ep)
	}
}

// claimReady returns the sandbox's pod IP once the claim's Ready condition
// is true.
func claimReady(c *unstructured.Unstructured) (string, bool) {
	ips, _, _ := unstructured.NestedStringSlice(c.Object, "status", "sandbox", "podIPs")
	conds, _, _ := unstructured.NestedSlice(c.Object, "status", "conditions")
	if len(ips) == 0 {
		return "", false
	}
	for _, x := range conds {
		if m, ok := x.(map[string]any); ok && m["type"] == "Ready" {
			return ips[0], m["status"] == "True"
		}
	}
	return "", false
}

// Destroy deletes the claim; its controller deletes the sandbox and pod.
func (b *AgentSandbox) Destroy(ctx context.Context, id string) error {
	err := b.Client.Delete(ctx, b.claim(id))
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// List returns this agent's live claims. A claim that was ready and lost its
// pod is left out, so reconciliation marks the sandbox dead.
func (b *AgentSandbox) List(ctx context.Context) ([]string, error) {
	var l unstructured.UnstructuredList
	l.SetGroupVersionKind(claimGVK.GroupVersion().WithKind("SandboxClaimList"))
	if err := b.Client.List(ctx, &l, client.InNamespace(b.Namespace), client.MatchingLabels{v1.LabelAgent: b.Agent}); err != nil {
		return nil, err
	}
	var ids []string
	for i := range l.Items {
		c := &l.Items[i]
		if _, ready := claimReady(c); ready && c.GetDeletionTimestamp() == nil {
			ids = append(ids, c.GetName())
		}
	}
	return ids, nil
}

var _ backend.Backend = (*AgentSandbox)(nil)
