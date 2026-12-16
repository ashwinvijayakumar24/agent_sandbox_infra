// Command asi-poolmgr keeps a pool of warm sandboxes on this node using the
// process, docker, podman or kubernetes backend. With kubernetes it claims
// pods from a SandboxPool that asi-k8s-controller keeps warm, so it must run
// where pod IPs are reachable (inside the cluster). The Firecracker node
// agent is a separate command.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/backend"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/backend/kube"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/cli"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/metrics"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/poolmgr"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

func main() {
	dsn := flag.String("dsn", cli.Env("ASI_DSN", ""), "Postgres DSN")
	kind := flag.String("backend", "process", "process | docker | podman | firecracker | kubernetes | agent-sandbox")
	pool := flag.String("pool", "default", "pool name")
	target := flag.Int("target", 16, "warm sandboxes to keep (the starting value with --auto)")
	auto := flag.Bool("auto", false, "adapt the target to demand: claim rate x p90 create time x 1.5, growing while tasks wait")
	onDemand := flag.Bool("on-demand", false, "cold arm: create a sandbox only when a task waits for one (target = waiting tasks / agents, up to --max)")
	minT := flag.Int("min", 2, "smallest adaptive target")
	maxT := flag.Int("max", 64, "largest adaptive target (bound it by node memory)")
	maxCreating := flag.Int("max-creating", 8, "concurrent creations")
	maxTotal := flag.Int("max-total", 0, "cap on all live sandboxes of this pool manager, in use or idle (0: no cap); set it to the node's sandbox budget when callers reach sandboxes without the scheduler (RunOnce)")
	advertise := flag.String("advertise", "127.0.0.1", "address workers use to reach sandboxes on this node")
	image := flag.String("image", "asi-sandbox:dev", "sandbox image (docker/podman)")
	noNet := flag.Bool("no-network", runtime.GOOS == "linux", "containers get no network; sandboxd is reached through a Unix socket this process forwards (Linux only)")
	memMB := flag.Int("memory-mb", 1024, "per-sandbox memory limit (docker/podman; 0 = none, e.g. rootless Podman without cgroup delegation)")
	pids := flag.Int("pids-limit", 256, "per-sandbox process limit (docker/podman; 0 = none)")
	sandboxdBin := flag.String("sandboxd", "", "sandboxd binary (process backend; default: next to this binary)")
	baseDir := flag.String("dir", filepath.Join(os.TempDir(), "asi-pool"), "per-sandbox directories (process and firecracker backends; node-local)")
	id := flag.String("id", fmt.Sprintf("ag-%s-%d", cli.Hostname(), os.Getpid()), "agent id")
	metricsAddr := flag.String("metrics", "", "address for /metrics")
	k8sNS := flag.String("k8s-namespace", cli.Env("POD_NAMESPACE", "default"), "namespace of the SandboxPool (kubernetes)")
	k8sPool := flag.String("k8s-pool", "", "SandboxPool to claim pods from (kubernetes; default: --pool)")
	k8sAgentPod := flag.String("k8s-agent-pod", cli.Env("POD_NAME", ""), "this agent's pod name, recorded on claimed pods so the controller can reclaim them if the pod vanishes (kubernetes)")
	k8sPort := flag.Int("k8s-port", 7000, "sandboxd port in sandbox pods (kubernetes)")
	kubeQPS := flag.Float64("kube-qps", 0, "client-side limit on Kubernetes API requests per second (0: controller-runtime's default, no limit; client-go's own default is 5)")
	kubeBurst := flag.Int("kube-burst", 0, "burst for --kube-qps (0: twice the rate)")
	fcBin := flag.String("fc-bin", "firecracker", "firecracker binary (firecracker)")
	fcKernel := flag.String("fc-kernel", "", "guest kernel, uncompressed vmlinux (firecracker)")
	fcRootfs := flag.String("fc-rootfs", "", "guest ext4 root filesystem, attached read-only (firecracker)")
	fcVCPUs := flag.Int("fc-vcpus", 1, "vCPUs per VM (firecracker)")
	fcMemMB := flag.Int("fc-mem-mb", 512, "memory per VM in MiB, fixed at boot (firecracker)")
	fcSnapshot := flag.Bool("fc-snapshot", false, "create VMs by restoring a snapshot of a booted template VM (firecracker)")
	fcBudgetMB := flag.Int("fc-mem-budget-mb", 0, "cap on the sum of VM memory on this node; keep it below the job's memory (firecracker; 0 = none)")
	flag.Parse()
	if *kind == "kubernetes" {
		*id = kube.LabelValue(*id) // stored as a pod label
	}
	log := cli.Logger("poolmgr").With("agent", *id)
	ctx, stop := cli.SignalContext()
	defer stop()
	s, err := store.Open(ctx, *dsn, 8)
	if err != nil {
		log.Error("open store", "err", err)
		os.Exit(1)
	}
	defer s.Close()
	metrics.Serve(*metricsAddr)
	var b backend.Backend
	switch *kind {
	case "process":
		bin := *sandboxdBin
		if bin == "" {
			exe, _ := os.Executable()
			bin = filepath.Join(filepath.Dir(exe), "sandboxd")
		}
		b = backend.NewProcess(bin, filepath.Join(*baseDir, *id), *advertise)
	case "docker", "podman":
		b = &backend.Container{CLI: *kind, Image: *image, Agent: *id, Advertise: *advertise, MemoryMB: *memMB, PidsLimit: *pids,
			NoNetwork: *noNet, SockDir: filepath.Join(os.TempDir(), "asi-sock-"+*id)}
	case "firecracker":
		if *fcKernel == "" || *fcRootfs == "" {
			log.Error("firecracker needs --fc-kernel and --fc-rootfs")
			os.Exit(2)
		}
		b = &backend.Firecracker{Bin: *fcBin, Kernel: *fcKernel, Rootfs: *fcRootfs, Dir: filepath.Join(*baseDir, *id),
			Advertise: *advertise, VCPUs: *fcVCPUs, MemoryMB: *fcMemMB, MemBudgetMB: *fcBudgetMB, Snapshot: *fcSnapshot}
	case "kubernetes", "agent-sandbox":
		cfg, err := ctrl.GetConfig()
		if err != nil {
			log.Error("kubernetes config", "err", err)
			os.Exit(1)
		}
		kube.SetRateLimit(cfg, *kubeQPS, *kubeBurst)
		c, err := kube.NewClient(cfg)
		if err != nil {
			log.Error("kubernetes client", "err", err)
			os.Exit(1)
		}
		if *k8sPool == "" {
			*k8sPool = *pool
		}
		if *kind == "agent-sandbox" {
			b = &kube.AgentSandbox{Client: c, Namespace: *k8sNS, WarmPool: *k8sPool, Agent: *id, Port: *k8sPort}
			break
		}
		b = &kube.Backend{Client: c, Namespace: *k8sNS, Pool: *k8sPool, Agent: *id, AgentPod: *k8sAgentPod, Port: *k8sPort}
	default:
		log.Error("unknown backend", "backend", *kind)
		os.Exit(2)
	}
	cfg := poolmgr.Config{AgentID: *id, Pool: *pool, Node: cli.Hostname(), Target: *target, MaxCreating: *maxCreating, MaxTotal: *maxTotal}
	if *onDemand {
		cfg.Auto = &poolmgr.Sizing{Max: *maxT, OnDemand: true}
		cfg.Target = 0
	} else if *auto {
		cfg.Auto = &poolmgr.Sizing{Min: *minT, Max: *maxT}
	}
	m := poolmgr.New(s, b, cfg, log)
	if err := m.Run(ctx); err != nil {
		log.Error("poolmgr", "err", err)
		os.Exit(1)
	}
}
