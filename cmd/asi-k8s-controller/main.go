// Command asi-k8s-controller runs the SandboxPool controller
// (internal/k8s/poolctl). It runs in the cluster as a Deployment
// (deploy/k8s/controller.yaml) or from a laptop against a kubeconfig.
package main

import (
	"flag"
	"os"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	v1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/api/k8s/v1alpha1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/backend/kube"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/k8s/poolctl"
)

func main() {
	metricsAddr := flag.String("metrics", ":8080", "address for controller metrics ('0' disables)")
	probeAddr := flag.String("probes", ":8081", "address for /healthz and /readyz")
	leaderElect := flag.Bool("leader-elect", false, "use a Lease so only one replica reconciles")
	namespace := flag.String("namespace", "", "watch only this namespace (default: all)")
	resync := flag.Duration("resync", 30*time.Second, "reconcile every pool at least this often")
	maxCreate := flag.Int("max-create", 32, "pod creations per reconcile pass")
	kubeQPS := flag.Float64("kube-qps", 0, "client-side limit on Kubernetes API requests per second (0: controller-runtime's default, no limit; client-go's own default is 5)")
	kubeBurst := flag.Int("kube-burst", 0, "burst for --kube-qps (0: twice the rate)")
	opts := zap.Options{}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))
	lg := ctrl.Log.WithName("asi-k8s-controller")

	// Cache only sandbox pods, not every pod in the cluster.
	cacheOpts := cache.Options{ByObject: map[client.Object]cache.ByObject{
		&corev1.Pod{}: {Label: labels.SelectorFromSet(labels.Set{v1.LabelRole: v1.RoleSandbox})},
	}}
	if *namespace != "" {
		cacheOpts.DefaultNamespaces = map[string]cache.Config{*namespace: {}}
	}
	kcfg := ctrl.GetConfigOrDie()
	kube.SetRateLimit(kcfg, *kubeQPS, *kubeBurst)
	mgr, err := ctrl.NewManager(kcfg, ctrl.Options{
		Scheme:                        poolctl.NewScheme(),
		Cache:                         cacheOpts,
		Metrics:                       metricsserver.Options{BindAddress: *metricsAddr},
		HealthProbeBindAddress:        *probeAddr,
		LeaderElection:                *leaderElect,
		LeaderElectionID:              "asi-k8s-controller.sandbox.asi.dev",
		LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		lg.Error(err, "manager")
		os.Exit(1)
	}
	r := &poolctl.Reconciler{Resync: *resync, MaxCreatePerReconcile: *maxCreate}
	if err := r.SetupWithManager(mgr); err != nil {
		lg.Error(err, "setup")
		os.Exit(1)
	}
	_ = mgr.AddHealthzCheck("healthz", healthz.Ping)
	_ = mgr.AddReadyzCheck("readyz", healthz.Ping)
	lg.Info("starting")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		lg.Error(err, "manager stopped")
		os.Exit(1)
	}
}
