// Command sandboxd runs inside a sandbox and executes commands for the worker.
//
//	sandboxd --listen tcp://0.0.0.0:7000
//	sandboxd --listen vsock://:7000          (inside a Firecracker VM)
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox/proc"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
)

func main() {
	listen := flag.String("listen", "tcp://127.0.0.1:7000", "tcp://host:port, unix:///path, or vsock://:port")
	session := flag.String("session-dir", "/work", "persistent session directory")
	runBase := flag.String("run-base", "/tmp/asi-runs", "where per-call run directories go")
	userName := flag.String("user", "sandbox", "run commands as this user when started as root ('' = do not drop)")
	cgroup := flag.String("cgroup-root", "auto", "cgroup v2 directory for per-run cgroups: auto, off, or a path")
	maxConc := flag.Int("max-concurrent", 0, "bound on concurrent Run/Exec calls (0 = unbounded)")
	id := flag.String("id", os.Getenv("ASI_SANDBOX_ID"), "sandbox id reported by Health")
	pathEnv := flag.String("path", "/usr/local/bin:/usr/bin:/bin", "PATH for commands")
	vmInitF := flag.Bool("vm-init", false, "run as PID 1 of a Firecracker guest: mount /proc, cgroups and tmpfs dirs,\n"+
		"then run sandboxd as a child and reap orphans (see vminit_linux.go)")
	vmWorkMB := flag.Int("vm-work-mb", 256, "with --vm-init: size of the memory-backed /work")
	vmTmpMB := flag.Int("vm-tmp-mb", 256, "with --vm-init: size of the memory-backed /tmp")
	podPID := flag.Bool("pod-pid-namespace", false, "the process namespace holds only this sandbox's Kubernetes pod (PID 1 is its pause process), so\n"+
		"Reset kills every other process; never set on a shared host")
	external := flag.String("external-capabilities", "", "comma-separated protections enforced outside sandboxd (for example no_network by a\n"+
		"Kubernetes NetworkPolicy, fs_write_isolation by a read-only root filesystem); reported as capabilities, and checked by the conformance suite")
	flag.Parse()
	if *vmInitF {
		vmInit(os.Args[1:], *userName, *vmWorkMB, *vmTmpMB) // never returns
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))

	opt := proc.Options{Path: *pathEnv}
	if os.Geteuid() == 0 && *userName != "" {
		u, err := user.Lookup(*userName)
		if err != nil {
			log.Error("sandbox user not found; refusing to run commands as root", "user", *userName, "err", err)
			os.Exit(1)
		}
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		opt.Credential = &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
	}
	switch *cgroup {
	case "off":
	case "auto":
		if root, err := setupCgroups(); err == nil {
			opt.CgroupRoot = root
		} else {
			log.Warn("cgroups unavailable; process and memory limits fall back to rlimits", "err", err)
		}
	default:
		opt.CgroupRoot = *cgroup
	}

	var extra []string
	if !hasNetwork() {
		extra = append(extra, "no_network")
	}
	for _, c := range strings.Split(*external, ",") {
		if c = strings.TrimSpace(c); c != "" && !slices.Contains(extra, c) {
			extra = append(extra, c)
		}
	}
	srv, err := sandboxd.New(sandboxd.Config{SessionDir: *session, RunBase: *runBase, SandboxID: *id, MaxConcurrent: *maxConc, Proc: opt, ExtraCapabilities: extra, PodPIDNamespace: *podPID})
	if err != nil {
		log.Error("init", "err", err)
		os.Exit(1)
	}
	ln, err := listenOn(*listen)
	if err != nil {
		log.Error("listen", "addr", *listen, "err", err)
		os.Exit(1)
	}
	hs := sandboxd.NewHTTPServer(sandboxd.Handler(srv))
	log.Info("sandboxd ready", "addr", *listen, "capabilities", append(opt.Capabilities(), extra...), "uid_drop", opt.Credential != nil, "cgroup_root", opt.CgroupRoot)
	// A line on stdout the node agent can wait for without polling. It carries
	// the bound address, so callers can listen on port 0.
	fmt.Printf("SANDBOXD_READY %s\n", boundAddr(*listen, ln))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	if err := hs.Serve(ln); err != nil && err.Error() != "http: Server closed" {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}

func listenOn(addr string) (net.Listener, error) {
	switch {
	case strings.HasPrefix(addr, "tcp://"):
		return net.Listen("tcp", strings.TrimPrefix(addr, "tcp://"))
	case strings.HasPrefix(addr, "unix://"):
		p := strings.TrimPrefix(addr, "unix://")
		_ = os.Remove(p)
		ln, err := net.Listen("unix", p)
		if err == nil {
			// The host-side forwarder may run as another uid (rootful Docker).
			_ = os.Chmod(p, 0o666)
		}
		return ln, err
	case strings.HasPrefix(addr, "vsock://"):
		port, err := strconv.Atoi(strings.TrimPrefix(addr, "vsock://:"))
		if err != nil {
			return nil, err
		}
		return listenVsock(uint32(port))
	}
	return nil, fmt.Errorf("unknown listen address %q", addr)
}

// hasNetwork reports whether any non-loopback interface is up. A Firecracker
// guest with only vsock has none, so its commands cannot reach any network.
func hasNetwork() bool {
	ifs, err := net.Interfaces()
	if err != nil {
		return true
	}
	for _, i := range ifs {
		if i.Flags&net.FlagUp != 0 && i.Flags&net.FlagLoopback == 0 {
			return true
		}
	}
	return false
}

func boundAddr(listen string, ln net.Listener) string {
	switch {
	case strings.HasPrefix(listen, "tcp://"):
		return "tcp://" + ln.Addr().String()
	case strings.HasPrefix(listen, "unix://"):
		return listen
	}
	return listen
}
