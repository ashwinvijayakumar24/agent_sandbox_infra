// Package k8stest starts an envtest API server (a real kube-apiserver and
// etcd, no kubelet or controllers) with the SandboxPool CRD installed and
// the pool controller running. Tests skip when the envtest binaries are not
// installed; install them with
//
//	go run sigs.k8s.io/controller-runtime/tools/setup-envtest@release-0.25 use -p path
//
// and export the printed directory as KUBEBUILDER_ASSETS.
package k8stest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	v1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/api/k8s/v1alpha1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/k8s/poolctl"
)

// Env is a running test API server with the controller.
type Env struct {
	Client client.Client // uncached
	cancel context.CancelFunc
	env    *envtest.Environment
}

// Available reports whether envtest binaries are configured.
func Available() bool {
	d := os.Getenv("KUBEBUILDER_ASSETS")
	if d == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(d, "kube-apiserver"))
	return err == nil
}

func repoRoot() string {
	_, f, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(f), "..", "..", "..")
}

// Scheme has the core and SandboxPool types.
func Scheme() *k8sruntime.Scheme {
	s := k8sruntime.NewScheme()
	_ = clientgoscheme.AddToScheme(s)
	_ = v1.AddToScheme(s)
	return s
}

// Start launches envtest and, if withController, the pool controller with
// a short resync. Call Stop when done.
func Start(withController bool) (*Env, error) {
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join(repoRoot(), "deploy", "k8s", "crd")},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := env.Start()
	if err != nil {
		return nil, err
	}
	s := Scheme()
	c, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		_ = env.Stop()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Env{Client: c, cancel: cancel, env: env}
	if withController {
		mgr, err := ctrl.NewManager(cfg, ctrl.Options{
			Scheme:     s,
			Metrics:    metricsserver.Options{BindAddress: "0"},
			Controller: config.Controller{SkipNameValidation: ptrTrue()},
		})
		if err != nil {
			e.Stop()
			return nil, err
		}
		r := &poolctl.Reconciler{Resync: 500 * time.Millisecond}
		if err := r.SetupWithManager(mgr); err != nil {
			e.Stop()
			return nil, err
		}
		go func() {
			if err := mgr.Start(ctx); err != nil {
				fmt.Fprintln(os.Stderr, "manager:", err)
			}
		}()
	}
	return e, nil
}

func ptrTrue() *bool { b := true; return &b }

// Stop shuts everything down.
func (e *Env) Stop() {
	e.cancel()
	_ = e.env.Stop()
}

// Namespace creates a fresh namespace for one test.
func (e *Env) Namespace(t *testing.T) string {
	t.Helper()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "t-"}}
	if err := e.Client.Create(context.Background(), ns); err != nil {
		t.Fatal(err)
	}
	return ns.Name
}

// Pods lists the pods of a pool that are not being deleted.
func (e *Env) Pods(t *testing.T, ns, pool string) []corev1.Pod {
	t.Helper()
	var l corev1.PodList
	if err := e.Client.List(context.Background(), &l, client.InNamespace(ns), client.MatchingLabels{v1.LabelPool: pool}); err != nil {
		t.Fatal(err)
	}
	var out []corev1.Pod
	for _, p := range l.Items {
		if p.DeletionTimestamp == nil {
			out = append(out, p)
		}
	}
	return out
}

// Eventually polls cond for up to 15 s.
func Eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Consistently fails if cond turns false within d.
func Consistently(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if !cond() {
			t.Fatalf("%s did not hold", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// MarkReady sets a pod's status as the kubelet would for a running, ready
// sandbox at ip.
func (e *Env) MarkReady(t *testing.T, p *corev1.Pod, ip string) {
	t.Helper()
	p.Status = corev1.PodStatus{
		Phase: corev1.PodRunning, PodIP: ip,
		Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
	}
	if err := e.Client.Status().Update(context.Background(), p); err != nil {
		t.Fatal(err)
	}
}

// NewPool creates a SandboxPool.
func (e *Env) NewPool(t *testing.T, ns, name string, replicas int32) *v1.SandboxPool {
	t.Helper()
	p := &v1.SandboxPool{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
		Spec:       v1.SandboxPoolSpec{Replicas: replicas, Image: "asi-sandbox:dev"},
	}
	if err := e.Client.Create(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return p
}
