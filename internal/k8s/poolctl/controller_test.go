package poolctl_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/api/k8s/v1alpha1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/k8s/k8stest"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/k8s/poolctl"
)

var env *k8stest.Env

func TestMain(m *testing.M) {
	if !k8stest.Available() {
		fmt.Println("KUBEBUILDER_ASSETS not set: skipping envtest controller tests")
		os.Exit(0)
	}
	var err error
	env, err = k8stest.Start(true)
	if err != nil {
		fmt.Println("envtest:", err)
		os.Exit(1)
	}
	code := m.Run()
	env.Stop()
	os.Exit(code)
}

func setReplicas(t *testing.T, ns, name string, n int32) {
	t.Helper()
	var p v1.SandboxPool
	if err := env.Client.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: name}, &p); err != nil {
		t.Fatal(err)
	}
	patch := client.MergeFrom(p.DeepCopy())
	p.Spec.Replicas = n
	if err := env.Client.Patch(context.Background(), &p, patch); err != nil {
		t.Fatal(err)
	}
}

func TestCreatesHardenedWarmPods(t *testing.T) {
	ns := env.Namespace(t)
	env.NewPool(t, ns, "py", 3)
	k8stest.Eventually(t, "3 pods", func() bool { return len(env.Pods(t, ns, "py")) == 3 })

	p := env.Pods(t, ns, "py")[0]
	s := p.Spec
	c := s.Containers[0]
	switch {
	case s.AutomountServiceAccountToken == nil || *s.AutomountServiceAccountToken:
		t.Error("service-account token is mounted")
	case s.SecurityContext.RunAsNonRoot == nil || !*s.SecurityContext.RunAsNonRoot:
		t.Error("pod may run as root")
	case s.SecurityContext.SeccompProfile == nil || s.SecurityContext.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault:
		t.Error("no RuntimeDefault seccomp")
	case c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem:
		t.Error("root filesystem writable")
	case c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation:
		t.Error("privilege escalation allowed")
	case len(c.SecurityContext.Capabilities.Drop) != 1 || c.SecurityContext.Capabilities.Drop[0] != "ALL":
		t.Error("capabilities not dropped")
	case c.Resources.Limits.StorageEphemeral().IsZero():
		t.Error("no ephemeral-storage limit")
	case s.ShareProcessNamespace == nil || !*s.ShareProcessNamespace:
		t.Error("no shared process namespace (zombies would not be reaped)")
	case !slices.Contains(c.Args, "--pod-pid-namespace"):
		t.Error("shared process namespace without --pod-pid-namespace (Reset could not kill strays)")
	case s.RestartPolicy != corev1.RestartPolicyNever:
		t.Error("restart policy")
	}
	mounts := map[string]bool{}
	for _, m := range c.VolumeMounts {
		mounts[m.MountPath] = true
	}
	if !mounts["/work"] || !mounts["/tmp"] {
		t.Errorf("missing writable mounts: %v", mounts)
	}

	var np networkingv1.NetworkPolicy
	k8stest.Eventually(t, "network policy", func() bool {
		return env.Client.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: "py-sandbox"}, &np) == nil
	})
	if len(np.Spec.Egress) != 0 || len(np.Spec.PolicyTypes) != 2 {
		t.Errorf("egress not denied: %+v", np.Spec)
	}
	k8stest.Eventually(t, "status warm=3", func() bool {
		var pool v1.SandboxPool
		_ = env.Client.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: "py"}, &pool)
		return pool.Status.Warm == 3 && pool.Status.ObservedGeneration == pool.Generation
	})
}

// A sandbox pod must leave a lost node within seconds; Kubernetes' default
// of 300 s left tasks hanging in dead sandboxes on EC2.
func TestPodsLeaveLostNodesQuickly(t *testing.T) {
	got := map[string]int64{}
	for _, tol := range poolctl.BuildPod(&v1.SandboxPool{}).Spec.Tolerations {
		if tol.Effect == corev1.TaintEffectNoExecute && tol.TolerationSeconds != nil {
			got[tol.Key] = *tol.TolerationSeconds
		}
	}
	for _, key := range []string{corev1.TaintNodeUnreachable, corev1.TaintNodeNotReady} {
		if s, ok := got[key]; !ok || s > 10 {
			t.Errorf("toleration for %s: %d s, set %v; want at most 10 s", key, s, ok)
		}
	}
}

func TestReplacesDeadPod(t *testing.T) {
	ns := env.Namespace(t)
	env.NewPool(t, ns, "py", 3)
	k8stest.Eventually(t, "3 pods", func() bool { return len(env.Pods(t, ns, "py")) == 3 })
	victim := env.Pods(t, ns, "py")[0]
	victim.Status.Phase = corev1.PodFailed
	if err := env.Client.Status().Update(context.Background(), &victim); err != nil {
		t.Fatal(err)
	}
	k8stest.Eventually(t, "dead pod replaced", func() bool {
		pods := env.Pods(t, ns, "py")
		for _, p := range pods {
			if p.Name == victim.Name {
				return false
			}
		}
		return len(pods) == 3
	})

	// A pod deleted outright (for example by a node failure or kubectl) is
	// replaced as well.
	gone := env.Pods(t, ns, "py")[1]
	if err := env.Client.Delete(context.Background(), &gone); err != nil {
		t.Fatal(err)
	}
	k8stest.Eventually(t, "deleted pod replaced", func() bool {
		pods := env.Pods(t, ns, "py")
		for _, p := range pods {
			if p.Name == gone.Name {
				return false
			}
		}
		return len(pods) == 3
	})
}

func TestCleansUpOrphans(t *testing.T) {
	ns := env.Namespace(t)
	pool := env.NewPool(t, ns, "py", 2)
	k8stest.Eventually(t, "2 pods", func() bool { return len(env.Pods(t, ns, "py")) == 2 })

	// A pod carrying the pool label but not owned by the pool (left over
	// from an earlier pool of the same name, or made by hand).
	stray := poolctl.BuildPod(pool)
	stray.OwnerReferences = nil
	stray.GenerateName = "stray-"
	if err := env.Client.Create(context.Background(), stray); err != nil {
		t.Fatal(err)
	}
	k8stest.Eventually(t, "stray pod deleted", func() bool {
		for _, p := range env.Pods(t, ns, "py") {
			if p.Name == stray.Name {
				return false
			}
		}
		return true
	})

	// Pods whose pool is gone. envtest runs no garbage collector, so this
	// shows the controller itself removes them, not owner references.
	if err := env.Client.Delete(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	k8stest.Eventually(t, "pods of deleted pool removed", func() bool { return len(env.Pods(t, ns, "py")) == 0 })

	// A labelled pod for a pool that never existed.
	ghost := poolctl.BuildPod(&v1.SandboxPool{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "ghost"}, Spec: v1.SandboxPoolSpec{Image: "x"}})
	ghost.OwnerReferences = nil
	if err := env.Client.Create(context.Background(), ghost); err != nil {
		t.Fatal(err)
	}
	k8stest.Eventually(t, "ghost pool pod removed", func() bool { return len(env.Pods(t, ns, "ghost")) == 0 })
}

func TestResize(t *testing.T) {
	ns := env.Namespace(t)
	env.NewPool(t, ns, "py", 2)
	k8stest.Eventually(t, "2 pods", func() bool { return len(env.Pods(t, ns, "py")) == 2 })

	setReplicas(t, ns, "py", 6)
	k8stest.Eventually(t, "grow to 6", func() bool { return len(env.Pods(t, ns, "py")) == 6 })
	k8stest.Consistently(t, "no over-creation", time.Second, func() bool { return len(env.Pods(t, ns, "py")) == 6 })

	// Mark two pods ready; shrinking must keep ready pods over unready ones.
	pods := env.Pods(t, ns, "py")
	keep := map[string]bool{}
	for i := 0; i < 2; i++ {
		env.MarkReady(t, &pods[i], "10.0.0.1")
		keep[pods[i].Name] = true
	}
	setReplicas(t, ns, "py", 2)
	k8stest.Eventually(t, "shrink to 2", func() bool { return len(env.Pods(t, ns, "py")) == 2 })
	for _, p := range env.Pods(t, ns, "py") {
		if !keep[p.Name] {
			t.Errorf("kept unready pod %s, deleted a ready one", p.Name)
		}
	}

	setReplicas(t, ns, "py", 0)
	k8stest.Eventually(t, "shrink to 0", func() bool { return len(env.Pods(t, ns, "py")) == 0 })
}

func TestClaimedPodsDoNotCount(t *testing.T) {
	ns := env.Namespace(t)
	env.NewPool(t, ns, "py", 2)
	k8stest.Eventually(t, "2 pods", func() bool { return len(env.Pods(t, ns, "py")) == 2 })
	p := env.Pods(t, ns, "py")[0]
	patch := client.MergeFrom(p.DeepCopy())
	p.Labels[v1.LabelSandbox] = "sb-1"
	if err := env.Client.Patch(context.Background(), &p, patch); err != nil {
		t.Fatal(err)
	}
	k8stest.Eventually(t, "replacement for the claimed pod", func() bool { return len(env.Pods(t, ns, "py")) == 3 })

	// Shrinking never touches a claimed pod.
	setReplicas(t, ns, "py", 0)
	k8stest.Eventually(t, "only the claimed pod left", func() bool {
		pods := env.Pods(t, ns, "py")
		return len(pods) == 1 && pods[0].Name == p.Name
	})

	// A claimed pod that dies is deleted and not replaced (its sandbox state
	// is gone; the pool manager marks the sandbox dead).
	p.Status.Phase = corev1.PodFailed
	if err := env.Client.Status().Update(context.Background(), &p); err != nil {
		t.Fatal(err)
	}
	k8stest.Eventually(t, "dead claimed pod deleted", func() bool { return len(env.Pods(t, ns, "py")) == 0 })
}

func TestReclaimsPodsOfVanishedAgent(t *testing.T) {
	ns := env.Namespace(t)
	env.NewPool(t, ns, "py", 1)
	k8stest.Eventually(t, "1 pod", func() bool { return len(env.Pods(t, ns, "py")) == 1 })
	agent := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "poolmgr-0"},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "x"}}},
	}
	if err := env.Client.Create(context.Background(), agent); err != nil {
		t.Fatal(err)
	}
	claim := func(p corev1.Pod, id, agentPod string) {
		patch := client.MergeFrom(p.DeepCopy())
		p.Labels[v1.LabelSandbox] = id
		if agentPod != "" {
			p.Annotations = map[string]string{v1.AnnotationAgentPod: agentPod}
		}
		if err := env.Client.Patch(context.Background(), &p, patch); err != nil {
			t.Fatal(err)
		}
	}
	claim(env.Pods(t, ns, "py")[0], "sb-live", "poolmgr-0")
	k8stest.Eventually(t, "replacement", func() bool { return len(env.Pods(t, ns, "py")) == 2 })
	for _, p := range env.Pods(t, ns, "py") {
		if p.Labels[v1.LabelSandbox] == "" {
			claim(p, "sb-outside", "") // claimed by an agent outside the cluster
		}
	}
	k8stest.Eventually(t, "replacement", func() bool { return len(env.Pods(t, ns, "py")) == 3 })
	k8stest.Consistently(t, "live agent's pod kept", time.Second, func() bool { return len(env.Pods(t, ns, "py")) == 3 })

	if err := env.Client.Delete(context.Background(), agent); err != nil {
		t.Fatal(err)
	}
	k8stest.Eventually(t, "vanished agent's pod deleted", func() bool {
		for _, p := range env.Pods(t, ns, "py") {
			if p.Labels[v1.LabelSandbox] == "sb-live" {
				return false
			}
		}
		return true
	})
	var outside bool
	for _, p := range env.Pods(t, ns, "py") {
		outside = outside || p.Labels[v1.LabelSandbox] == "sb-outside"
	}
	if !outside {
		t.Fatal("pod claimed without an agent-pod annotation was deleted")
	}
}

func TestReplacesOutdatedWarmPods(t *testing.T) {
	ns := env.Namespace(t)
	env.NewPool(t, ns, "py", 2)
	k8stest.Eventually(t, "2 pods", func() bool { return len(env.Pods(t, ns, "py")) == 2 })
	old := map[string]bool{}
	for _, p := range env.Pods(t, ns, "py") {
		old[p.Name] = true
	}
	var pool v1.SandboxPool
	if err := env.Client.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: "py"}, &pool); err != nil {
		t.Fatal(err)
	}
	patch := client.MergeFrom(pool.DeepCopy())
	pool.Spec.Image = "asi-sandbox:v2"
	if err := env.Client.Patch(context.Background(), &pool, patch); err != nil {
		t.Fatal(err)
	}
	k8stest.Eventually(t, "pods rebuilt with the new image", func() bool {
		pods := env.Pods(t, ns, "py")
		if len(pods) != 2 {
			return false
		}
		for _, p := range pods {
			if old[p.Name] || p.Spec.Containers[0].Image != "asi-sandbox:v2" {
				return false
			}
		}
		return true
	})
}
