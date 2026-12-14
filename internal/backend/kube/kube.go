// Package kube is the Kubernetes backend. It does not create pods itself:
// the SandboxPool controller (internal/k8s/poolctl) keeps warm pods, and
// Create claims one of them by labelling it with the sandbox id. See
// docs/DECISIONS.md D6 for why the node agent goes through the pool rather
// than creating pods directly.
package kube

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/api/k8s/v1alpha1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/backend"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/k8s/poolctl"
)

// AnnotationClaimedAt records when a pod was claimed (RFC 3339).
const AnnotationClaimedAt = "sandbox.asi.dev/claimed-at"

// Backend claims warm pods from one SandboxPool.
type Backend struct {
	// Client must read without a cache: a cached list can offer a pod that
	// another agent claimed a moment ago. The optimistic lock would still
	// reject the claim, but every such retry costs a round trip.
	Client    client.Client
	Namespace string
	Pool      string
	// Agent is this node agent's id; it is stored as a label so List sees
	// only this agent's sandboxes. It must be a valid label value.
	Agent string
	// AgentPod is the name of the pod this agent runs in, if any. It is
	// recorded on claimed pods so the controller can delete them if the
	// agent's pod disappears without cleaning up (for example a node loss).
	AgentPod string
	// Port is sandboxd's port in the pod (default 7000).
	Port int
	// Poll is how often Create looks again when no warm pod is ready
	// (default 50 ms).
	Poll time.Duration
	// Healthy checks a claimed pod's sandboxd (default backend.WaitHealthy
	// with a 30 s budget). Tests replace it, because envtest has no kubelet
	// and therefore no running sandboxd.
	Healthy func(ctx context.Context, endpoint string) error
}

// NewClient returns an uncached client with the core and SandboxPool types.
func NewClient(cfg *rest.Config) (client.Client, error) {
	return client.New(cfg, client.Options{Scheme: poolctl.NewScheme()})
}

var labelValue = regexp.MustCompile(`^(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])?$`)

// LabelValue turns s into a valid label value (at most 63 characters,
// alphanumeric at both ends).
func LabelValue(s string) string {
	b := []byte(s)
	for i, c := range b {
		if ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.'; !ok {
			b[i] = '-'
		}
	}
	out := strings.Trim(string(b), "-_.")
	if len(out) > 63 {
		out = strings.Trim(out[:63], "-_.")
	}
	return out
}

// Name implements backend.Backend.
func (b *Backend) Name() string { return "kubernetes" }

func (b *Backend) port() int {
	if b.Port > 0 {
		return b.Port
	}
	return 7000
}

// ErrNoWarmPod is returned when Create's context ends before a warm pod
// became available.
var ErrNoWarmPod = errors.New("no warm pod available")

// Create claims a ready, unclaimed pod of the pool for sandbox id and
// returns its sandboxd endpoint. The claim is a label patch guarded by the
// pod's resourceVersion, so two agents (or the controller deleting extras
// on a resize) can never both win the same pod.
func (b *Backend) Create(ctx context.Context, id string) (string, error) {
	if !labelValue.MatchString(id) || len(id) > 63 {
		return "", fmt.Errorf("sandbox id %q is not a valid label value", id)
	}
	poll := b.Poll
	if poll <= 0 {
		poll = 50 * time.Millisecond
	}
	for {
		pod, err := b.claimOne(ctx, id)
		if err != nil {
			// The deadline can run out inside an API call as well as between
			// polls; callers should see the same error either way.
			if ctx.Err() != nil {
				return "", fmt.Errorf("pool %s/%s: %w: %v", b.Namespace, b.Pool, ErrNoWarmPod, ctx.Err())
			}
			return "", err
		}
		if pod != nil {
			ep := fmt.Sprintf("tcp://%s:%d", pod.Status.PodIP, b.port())
			healthy := b.Healthy
			if healthy == nil {
				healthy = func(ctx context.Context, ep string) error {
					hctx, cancel := context.WithTimeout(ctx, 30*time.Second)
					defer cancel()
					return backend.WaitHealthy(hctx, ep)
				}
			}
			if err := healthy(ctx, ep); err != nil {
				_ = b.Destroy(context.Background(), id)
				return "", err
			}
			return ep, nil
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("pool %s/%s: %w: %v", b.Namespace, b.Pool, ErrNoWarmPod, ctx.Err())
		case <-time.After(poll):
		}
	}
}

// claimOne tries each ready warm pod once, in random order. It returns
// nil, nil when none could be claimed.
func (b *Backend) claimOne(ctx context.Context, id string) (*corev1.Pod, error) {
	var pods corev1.PodList
	if err := b.Client.List(ctx, &pods, client.InNamespace(b.Namespace), client.MatchingLabels{v1.LabelPool: b.Pool}); err != nil {
		return nil, err
	}
	var cands []*corev1.Pod
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.Labels[v1.LabelSandbox] == "" && poolctl.Ready(p) && !poolctl.Dead(p) {
			cands = append(cands, p)
		}
	}
	rand.Shuffle(len(cands), func(i, j int) { cands[i], cands[j] = cands[j], cands[i] })
	for _, p := range cands {
		patch := client.MergeFromWithOptions(p.DeepCopy(), client.MergeFromWithOptimisticLock{})
		p.Labels[v1.LabelSandbox] = id
		p.Labels[v1.LabelAgent] = b.Agent
		if p.Annotations == nil {
			p.Annotations = map[string]string{}
		}
		p.Annotations[AnnotationClaimedAt] = time.Now().UTC().Format(time.RFC3339Nano)
		if b.AgentPod != "" {
			p.Annotations[v1.AnnotationAgentPod] = b.AgentPod
		}
		err := b.Client.Patch(ctx, p, patch)
		switch {
		case err == nil:
			return p, nil
		case apierrors.IsConflict(err), apierrors.IsNotFound(err):
			continue // someone else got it, or it was deleted
		default:
			return nil, err
		}
	}
	return nil, nil
}

// Destroy deletes the pod claimed as sandbox id, without a grace period.
// A missing pod is not an error.
func (b *Backend) Destroy(ctx context.Context, id string) error {
	err := b.Client.DeleteAllOf(ctx, &corev1.Pod{}, client.InNamespace(b.Namespace),
		client.MatchingLabels{v1.LabelPool: b.Pool, v1.LabelSandbox: id}, client.GracePeriodSeconds(0))
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// List returns the ids of live pods this agent has claimed. Pods that are
// terminating or dead are left out, so the pool manager's reconciliation
// marks their sandboxes dead.
func (b *Backend) List(ctx context.Context) ([]string, error) {
	var pods corev1.PodList
	if err := b.Client.List(ctx, &pods, client.InNamespace(b.Namespace),
		client.MatchingLabels{v1.LabelPool: b.Pool, v1.LabelAgent: b.Agent}); err != nil {
		return nil, err
	}
	var ids []string
	for i := range pods.Items {
		p := &pods.Items[i]
		if id := p.Labels[v1.LabelSandbox]; id != "" && p.DeletionTimestamp == nil && !poolctl.Dead(p) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

var _ backend.Backend = (*Backend)(nil)

// ClaimedAt returns when a pod was claimed, if recorded.
func ClaimedAt(p *corev1.Pod) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, p.Annotations[AnnotationClaimedAt])
	return t, err == nil
}
