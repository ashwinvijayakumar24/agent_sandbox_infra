package kube_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"

	v1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/api/k8s/v1alpha1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/backend/kube"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/k8s/k8stest"
)

var env *k8stest.Env

func TestMain(m *testing.M) {
	if !k8stest.Available() {
		fmt.Println("KUBEBUILDER_ASSETS not set: skipping envtest backend tests")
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

func newBackend(ns, agent string) *kube.Backend {
	return &kube.Backend{Client: env.Client, Namespace: ns, Pool: "py", Agent: agent, Poll: 20 * time.Millisecond,
		Healthy: func(context.Context, string) error { return nil }}
}

// readyAll marks every unready pod of the pool ready, standing in for the
// kubelet, until stop is closed.
func readyAll(t *testing.T, ns string, stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case <-time.After(20 * time.Millisecond):
		}
		for _, p := range env.Pods(t, ns, "py") {
			if p.Status.PodIP == "" {
				p := p
				p.Status.Phase = "Running"
				p.Status.PodIP = "10.1.2.3"
				p.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
				_ = env.Client.Status().Update(context.Background(), &p)
			}
		}
	}
}

func TestClaimListDestroy(t *testing.T) {
	ns := env.Namespace(t)
	env.NewPool(t, ns, "py", 2)
	stop := make(chan struct{})
	defer close(stop)
	go readyAll(t, ns, stop)

	b := newBackend(ns, "ag-1")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ep, err := b.Create(ctx, "sb-one")
	if err != nil {
		t.Fatal(err)
	}
	if ep != "tcp://10.1.2.3:7000" {
		t.Fatalf("endpoint %q", ep)
	}
	ids, err := b.List(ctx)
	if err != nil || !slices.Equal(ids, []string{"sb-one"}) {
		t.Fatalf("list %v %v", ids, err)
	}
	other := newBackend(ns, "ag-2")
	if ids, _ := other.List(ctx); len(ids) != 0 {
		t.Fatalf("another agent sees %v", ids)
	}
	// The claimed pod no longer counts: the controller tops the pool up.
	k8stest.Eventually(t, "replacement pod", func() bool { return len(env.Pods(t, ns, "py")) == 3 })

	if err := b.Destroy(ctx, "sb-one"); err != nil {
		t.Fatal(err)
	}
	if err := b.Destroy(ctx, "sb-one"); err != nil {
		t.Fatalf("second destroy: %v", err)
	}
	if ids, _ := b.List(ctx); len(ids) != 0 {
		t.Fatalf("after destroy: %v", ids)
	}
}

func TestConcurrentClaimsAreExclusive(t *testing.T) {
	ns := env.Namespace(t)
	env.NewPool(t, ns, "py", 4)
	stop := make(chan struct{})
	defer close(stop)
	go readyAll(t, ns, stop)
	k8stest.Eventually(t, "4 ready pods", func() bool {
		n := 0
		for _, p := range env.Pods(t, ns, "py") {
			if p.Status.PodIP != "" {
				n++
			}
		}
		return n == 4
	})

	const agents, each = 3, 4
	var wg sync.WaitGroup
	errs := make(chan error, agents*each)
	for a := 0; a < agents; a++ {
		b := newBackend(ns, fmt.Sprintf("ag-%d", a))
		for i := 0; i < each; i++ {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				_, err := b.Create(ctx, id)
				errs <- err
			}(fmt.Sprintf("sb-%d-%d", a, i))
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	// Every sandbox id is on exactly one pod, and no pod has two.
	seen := map[string]string{}
	for _, p := range env.Pods(t, ns, "py") {
		id := p.Labels[v1.LabelSandbox]
		if id == "" {
			continue
		}
		if prev, ok := seen[id]; ok {
			t.Fatalf("sandbox %s on pods %s and %s", id, prev, p.Name)
		}
		seen[id] = p.Name
	}
	if len(seen) != agents*each {
		t.Fatalf("%d claimed pods, want %d", len(seen), agents*each)
	}
}

func TestCreateTimesOutWithoutWarmPods(t *testing.T) {
	ns := env.Namespace(t)
	env.NewPool(t, ns, "py", 0)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err := newBackend(ns, "ag-1").Create(ctx, "sb-x")
	if !errors.Is(err, kube.ErrNoWarmPod) {
		t.Fatalf("got %v", err)
	}
}

func TestFailedHealthCheckReleasesPod(t *testing.T) {
	ns := env.Namespace(t)
	env.NewPool(t, ns, "py", 1)
	stop := make(chan struct{})
	defer close(stop)
	go readyAll(t, ns, stop)
	b := newBackend(ns, "ag-1")
	b.Healthy = func(context.Context, string) error { return errors.New("sandboxd down") }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := b.Create(ctx, "sb-bad"); err == nil {
		t.Fatal("want error")
	}
	if ids, _ := b.List(ctx); len(ids) != 0 {
		t.Fatalf("failed create left %v", ids)
	}
}

func TestLabelValue(t *testing.T) {
	for in, want := range map[string]string{
		"ag-host-12":             "ag-host-12",
		"ag-My.Host:1/2":         "ag-My.Host-1-2",
		"-x-":                    "x",
		string(make([]byte, 70)): "",
	} {
		if got := kube.LabelValue(in); got != want {
			t.Errorf("LabelValue(%q) = %q, want %q", in, got, want)
		}
	}
}
