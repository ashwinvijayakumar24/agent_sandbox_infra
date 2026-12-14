// Package poolctl is the SandboxPool controller. It keeps spec.replicas
// warm sandbox pods for each pool, deletes dead and orphaned pods, resizes
// the pool when spec.replicas changes, and owns the pool's NetworkPolicy.
//
// Claiming is not done here: a node agent (internal/backend/kube) claims a
// warm pod by adding the sandbox-id label with an optimistic-lock patch.
// Claimed pods no longer count toward replicas, so the next reconcile
// starts a replacement.
package poolctl

import (
	"context"
	"sort"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/api/k8s/v1alpha1"
)

// Reconciler reconciles SandboxPools.
type Reconciler struct {
	// Client reads pools and writes everything (cached reads).
	Client client.Client
	// Reader lists pods without the cache. Counting pods from a stale cache
	// is how controllers over-create; an uncached list per reconcile is
	// cheap at this scale and needs no "expectations" bookkeeping.
	Reader client.Reader
	// MaxCreatePerReconcile bounds pod creations in one pass (default 32).
	MaxCreatePerReconcile int
	// Resync re-runs every pool this often even without events (default 30s).
	Resync time.Duration

	replaced atomic.Int64
}

// +kubebuilder:rbac:groups=sandbox.asi.dev,resources=sandboxpools,verbs=get;list;watch
// +kubebuilder:rbac:groups=sandbox.asi.dev,resources=sandboxpools/status,verbs=get;update;patch
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch;create;delete
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create;update;patch

// Reconcile brings one pool to its desired state. It is also called for a
// pool name that no longer exists (via pod events), and then deletes every
// pod still carrying that pool's label.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	lg := log.FromContext(ctx)
	var pool v1.SandboxPool
	err := r.Client.Get(ctx, req.NamespacedName, &pool)
	if apierrors.IsNotFound(err) {
		return ctrl.Result{}, r.deleteAllPods(ctx, req.Namespace, req.Name)
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	if pool.DeletionTimestamp != nil {
		return ctrl.Result{}, r.deleteAllPods(ctx, req.Namespace, req.Name)
	}
	if err := r.ensureNetworkPolicy(ctx, &pool); err != nil {
		return ctrl.Result{}, err
	}

	var pods corev1.PodList
	if err := r.Reader.List(ctx, &pods, client.InNamespace(pool.Namespace), client.MatchingLabels{v1.LabelPool: pool.Name}); err != nil {
		return ctrl.Result{}, err
	}
	var warm []*corev1.Pod
	var ready, claimed int32
	agentGone := map[string]bool{} // agent pod name -> gone, per pass
	hash := SpecHash(&pool)
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.DeletionTimestamp != nil {
			continue
		}
		if !ownedBy(p, pool.UID) {
			// A pod labelled for this pool but not created by this pool
			// object: left over from a deleted pool of the same name, or
			// made by hand. Either way it is not ours to hand out.
			lg.Info("deleting orphan pod", "pod", p.Name)
			if err := r.deletePod(ctx, p, false); err != nil {
				return ctrl.Result{}, err
			}
			continue
		}
		if Dead(p) {
			lg.Info("deleting dead pod", "pod", p.Name, "phase", p.Status.Phase, "claimed", p.Labels[v1.LabelSandbox] != "")
			if err := r.deletePod(ctx, p, false); err != nil {
				return ctrl.Result{}, err
			}
			r.replaced.Add(1)
			continue
		}
		if p.Labels[v1.LabelSandbox] != "" {
			gone, err := r.agentGone(ctx, p, agentGone)
			if err != nil {
				return ctrl.Result{}, err
			}
			if gone {
				lg.Info("deleting pod of a vanished agent", "pod", p.Name, "agent", p.Annotations[v1.AnnotationAgentPod])
				if err := r.deletePod(ctx, p, false); err != nil {
					return ctrl.Result{}, err
				}
				continue
			}
			claimed++
			continue
		}
		if p.Labels[v1.LabelSpecHash] != hash {
			// Built from an older spec (new image, limits or runtime class).
			// Replace it; the precondition keeps a just-claimed pod alive.
			lg.Info("replacing outdated warm pod", "pod", p.Name)
			if err := r.deletePod(ctx, p, true); err != nil && !apierrors.IsConflict(err) {
				return ctrl.Result{}, err
			}
			continue
		}
		warm = append(warm, p)
		if Ready(p) {
			ready++
		}
	}

	want := int(pool.Spec.Replicas)
	maxCreate := r.MaxCreatePerReconcile
	if maxCreate <= 0 {
		maxCreate = 32
	}
	requeue := time.Duration(0)
	switch {
	case len(warm) < want:
		n := want - len(warm)
		if n > maxCreate {
			n, requeue = maxCreate, time.Second
		}
		for i := 0; i < n; i++ {
			if err := r.Client.Create(ctx, BuildPod(&pool)); err != nil {
				return ctrl.Result{}, err
			}
		}
		lg.V(1).Info("created pods", "n", n)
	case len(warm) > want:
		// Delete the least useful pods first: not ready before ready, and
		// the youngest among equals (it has had the least time to warm up).
		sort.SliceStable(warm, func(i, j int) bool {
			ri, rj := Ready(warm[i]), Ready(warm[j])
			if ri != rj {
				return !ri
			}
			return warm[i].CreationTimestamp.After(warm[j].CreationTimestamp.Time)
		})
		for _, p := range warm[:len(warm)-want] {
			// The resourceVersion precondition makes the delete fail if a
			// node agent claimed this pod since we listed it.
			if err := r.deletePod(ctx, p, true); err != nil && !apierrors.IsConflict(err) {
				return ctrl.Result{}, err
			}
			if Ready(p) {
				ready--
			}
		}
		warm = warm[len(warm)-want:]
	}

	st := v1.SandboxPoolStatus{
		ObservedGeneration: pool.Generation, Warm: int32(len(warm)), Ready: ready, Claimed: claimed, Replaced: r.replaced.Load(),
	}
	if len(warm) < want {
		st.Warm = int32(want) // creations just issued; the next pass will confirm
	}
	if !equality.Semantic.DeepEqual(st, pool.Status) {
		pool.Status = st
		if err := r.Client.Status().Update(ctx, &pool); err != nil && !apierrors.IsConflict(err) {
			return ctrl.Result{}, err
		}
	}
	if requeue == 0 {
		requeue = r.Resync
		if requeue == 0 {
			requeue = 30 * time.Second
		}
	}
	return ctrl.Result{RequeueAfter: requeue}, nil
}

func (r *Reconciler) deletePod(ctx context.Context, p *corev1.Pod, precondition bool) error {
	opts := []client.DeleteOption{client.GracePeriodSeconds(0)}
	if precondition {
		rv := p.ResourceVersion
		opts = append(opts, client.Preconditions{ResourceVersion: &rv})
	}
	err := r.Client.Delete(ctx, p, opts...)
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// agentGone reports whether the agent pod that claimed p no longer exists
// (or is terminating). Pods claimed by an agent outside the cluster carry no
// agent-pod annotation and are never collected this way.
func (r *Reconciler) agentGone(ctx context.Context, p *corev1.Pod, memo map[string]bool) (bool, error) {
	name := p.Annotations[v1.AnnotationAgentPod]
	if name == "" {
		return false, nil
	}
	if g, ok := memo[name]; ok {
		return g, nil
	}
	var agent corev1.Pod
	err := r.Reader.Get(ctx, types.NamespacedName{Namespace: p.Namespace, Name: name}, &agent)
	gone := false
	switch {
	case apierrors.IsNotFound(err):
		gone = true
	case err != nil:
		return false, err
	default:
		gone = agent.DeletionTimestamp != nil || agent.Status.Phase == corev1.PodFailed || agent.Status.Phase == corev1.PodSucceeded
	}
	memo[name] = gone
	return gone, nil
}

func (r *Reconciler) deleteAllPods(ctx context.Context, ns, pool string) error {
	var pods corev1.PodList
	if err := r.Reader.List(ctx, &pods, client.InNamespace(ns), client.MatchingLabels{v1.LabelPool: pool}); err != nil {
		return err
	}
	for i := range pods.Items {
		if pods.Items[i].DeletionTimestamp != nil {
			continue
		}
		log.FromContext(ctx).Info("deleting pod of missing pool", "pod", pods.Items[i].Name)
		if err := r.deletePod(ctx, &pods.Items[i], false); err != nil {
			return err
		}
	}
	return nil
}

func (r *Reconciler) ensureNetworkPolicy(ctx context.Context, pool *v1.SandboxPool) error {
	want := BuildNetworkPolicy(pool)
	var have networkingv1.NetworkPolicy
	err := r.Client.Get(ctx, client.ObjectKeyFromObject(want), &have)
	if apierrors.IsNotFound(err) {
		return r.Client.Create(ctx, want)
	}
	if err != nil {
		return err
	}
	if equality.Semantic.DeepEqual(have.Spec, want.Spec) {
		return nil
	}
	have.Spec = want.Spec
	return r.Client.Update(ctx, &have)
}

func ownedBy(p *corev1.Pod, uid types.UID) bool {
	for _, o := range p.OwnerReferences {
		if o.Controller != nil && *o.Controller && o.UID == uid {
			return true
		}
	}
	return false
}

// Dead reports whether a pod can never serve again. Sandbox pods use
// restartPolicy Never, so any exit ends in phase Failed or Succeeded.
func Dead(p *corev1.Pod) bool {
	switch p.Status.Phase {
	case corev1.PodFailed, corev1.PodSucceeded:
		return true
	}
	for _, cs := range p.Status.ContainerStatuses {
		if cs.State.Terminated != nil {
			return true
		}
	}
	return false
}

// Ready reports whether the pod is running with its Ready condition true
// and an IP assigned.
func Ready(p *corev1.Pod) bool {
	if p.Status.Phase != corev1.PodRunning || p.Status.PodIP == "" || p.DeletionTimestamp != nil {
		return false
	}
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

// SetupWithManager registers the controller. Pod events are mapped to the
// pool named in the pod's label rather than through owner references, so
// pods whose pool is gone still trigger a reconcile that removes them.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.Client == nil {
		r.Client = mgr.GetClient()
	}
	if r.Reader == nil {
		r.Reader = mgr.GetAPIReader()
	}
	hasPoolLabel := predicate.NewPredicateFuncs(func(o client.Object) bool { return o.GetLabels()[v1.LabelPool] != "" })
	return ctrl.NewControllerManagedBy(mgr).
		For(&v1.SandboxPool{}).
		Owns(&networkingv1.NetworkPolicy{}).
		Watches(&corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []reconcile.Request {
			return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: o.GetNamespace(), Name: o.GetLabels()[v1.LabelPool]}}}
		}), builder.WithPredicates(hasPoolLabel)).
		Complete(r)
}
