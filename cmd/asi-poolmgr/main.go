// Command asi-poolmgr keeps a pool of warm sandboxes on this node using the
// process, docker or podman backend. (The Firecracker node agent and the
// Kubernetes controller are separate commands.)
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/backend"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/cli"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/metrics"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/poolmgr"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

func main() {
	dsn := flag.String("dsn", cli.Env("ASI_DSN", ""), "Postgres DSN")
	kind := flag.String("backend", "process", "process | docker | podman")
	pool := flag.String("pool", "default", "pool name")
	target := flag.Int("target", 16, "warm sandboxes to keep (the starting value with --auto)")
	auto := flag.Bool("auto", false, "adapt the target to demand: claim rate x p90 create time x 1.5, growing while tasks wait")
	minT := flag.Int("min", 2, "smallest adaptive target")
	maxT := flag.Int("max", 64, "largest adaptive target (bound it by node memory)")
	maxCreating := flag.Int("max-creating", 8, "concurrent creations")
	advertise := flag.String("advertise", "127.0.0.1", "address workers use to reach sandboxes on this node")
	image := flag.String("image", "asi-sandbox:dev", "sandbox image (docker/podman)")
	noNet := flag.Bool("no-network", runtime.GOOS == "linux", "containers get no network; sandboxd is reached through a Unix socket this process forwards (Linux only)")
	memMB := flag.Int("memory-mb", 1024, "per-sandbox memory limit (docker/podman; 0 = none, e.g. rootless Podman without cgroup delegation)")
	pids := flag.Int("pids-limit", 256, "per-sandbox process limit (docker/podman; 0 = none)")
	sandboxdBin := flag.String("sandboxd", "", "sandboxd binary (process backend; default: next to this binary)")
	baseDir := flag.String("dir", filepath.Join(os.TempDir(), "asi-pool"), "per-sandbox directories (process backend)")
	id := flag.String("id", fmt.Sprintf("ag-%s-%d", cli.Hostname(), os.Getpid()), "agent id")
	metricsAddr := flag.String("metrics", "", "address for /metrics")
	flag.Parse()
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
	default:
		log.Error("unknown backend", "backend", *kind)
		os.Exit(2)
	}
	cfg := poolmgr.Config{AgentID: *id, Pool: *pool, Node: cli.Hostname(), Target: *target, MaxCreating: *maxCreating}
	if *auto {
		cfg.Auto = &poolmgr.Sizing{Min: *minT, Max: *maxT}
	}
	m := poolmgr.New(s, b, cfg, log)
	if err := m.Run(ctx); err != nil {
		log.Error("poolmgr", "err", err)
		os.Exit(1)
	}
}
