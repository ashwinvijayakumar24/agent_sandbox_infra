package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
)

// Firecracker runs each sandbox as a Firecracker microVM on this node
// (PLAN.md section 2.5). The guest boots a read-only ext4 root filesystem
// whose init is sandboxd (--vm-init); it has no network device, only vsock.
// This process forwards a TCP port on Advertise to the VM's vsock, so
// workers on other nodes reach sandboxd while code in the VM cannot open
// any connection.
//
// No jailer: it needs root. Each Firecracker process runs as this user with
// Firecracker's default seccomp filter (PLAN.md section 2.6 says what that
// gives up).
type Firecracker struct {
	Bin       string // firecracker binary
	Kernel    string // guest kernel (uncompressed vmlinux), ideally on local disk
	Rootfs    string // ext4 root filesystem, attached read-only to every VM
	Dir       string // node-local directory for per-VM sockets, configs and logs
	Advertise string // address workers use to reach the forwarded ports
	VCPUs     int    // per VM
	MemoryMB  int    // per VM, fixed at boot
	// MemBudgetMB caps the sum of VM memory sizes on this node (0 = no cap).
	// All VMs share the Slurm job's memory limit; overcommitting it would let
	// the job's out-of-memory killer pick an arbitrary VM or the pool
	// manager itself, so creation is refused instead.
	MemBudgetMB int
	WorkMB      int // guest /work size (memory-backed)
	TmpMB       int // guest /tmp size (memory-backed)
	Port        uint32
	// BootTimeout bounds launch-to-Health (default 30 s).
	BootTimeout time.Duration

	mu  sync.Mutex
	vms map[string]*fcVM
}

type fcVM struct {
	cmd  *exec.Cmd
	fwd  net.Listener
	done chan struct{}
}

// Name implements Backend.
func (f *Firecracker) Name() string { return "firecracker" }

func (f *Firecracker) port() uint32 {
	if f.Port == 0 {
		return 7000
	}
	return f.Port
}

// bootArgs is the guest kernel command line. Everything after "--" is
// passed to init (sandboxd) as arguments.
func (f *Firecracker) bootArgs(id string) string {
	work, tmp := f.WorkMB, f.TmpMB
	if work <= 0 {
		work = 256
	}
	if tmp <= 0 {
		tmp = 256
	}
	return fmt.Sprintf("console=ttyS0 reboot=k panic=1 pci=off ro quiet init=/usr/local/bin/sandboxd -- "+
		"--vm-init --vm-work-mb %d --vm-tmp-mb %d --listen vsock://:%d --session-dir /work --user sandbox "+
		"--cgroup-root auto --id %s", work, tmp, f.port(), id)
}

// vmConfig is Firecracker's --config-file document.
func (f *Firecracker) vmConfig(id, dir string) ([]byte, error) {
	vcpus := f.VCPUs
	if vcpus <= 0 {
		vcpus = 1
	}
	mem := f.MemoryMB
	if mem <= 0 {
		mem = 512
	}
	cfg := map[string]any{
		"boot-source": map[string]any{"kernel_image_path": f.Kernel, "boot_args": f.bootArgs(id)},
		"drives": []map[string]any{{"drive_id": "rootfs", "path_on_host": f.Rootfs,
			"is_root_device": true, "is_read_only": true}},
		"machine-config": map[string]any{"vcpu_count": vcpus, "mem_size_mib": mem},
		// Each VM has its own vsock device, so every guest can use CID 3.
		"vsock": map[string]any{"guest_cid": 3, "uds_path": filepath.Join(dir, "v.sock")},
	}
	return json.MarshalIndent(cfg, "", "  ")
}

// Create boots a VM and returns a TCP endpoint forwarded to its sandboxd.
func (f *Firecracker) Create(ctx context.Context, id string) (string, error) {
	f.mu.Lock()
	if f.vms == nil {
		f.vms = map[string]*fcVM{}
	}
	mem := f.MemoryMB
	if mem <= 0 {
		mem = 512
	}
	n := 0
	for _, v := range f.vms {
		select {
		case <-v.done:
		default:
			n++
		}
	}
	if f.MemBudgetMB > 0 && (n+1)*mem > f.MemBudgetMB {
		f.mu.Unlock()
		return "", fmt.Errorf("firecracker: memory budget: %d VMs x %d MiB would exceed %d MiB", n+1, mem, f.MemBudgetMB)
	}
	vm := &fcVM{done: make(chan struct{})}
	f.vms[id] = vm
	f.mu.Unlock()

	fail := func(err error) (string, error) {
		_ = f.Destroy(context.Background(), id)
		return "", err
	}
	dir := filepath.Join(f.Dir, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fail(err)
	}
	cfg, err := f.vmConfig(id, dir)
	if err != nil {
		return fail(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vm.json"), cfg, 0o600); err != nil {
		return fail(err)
	}
	console, err := os.Create(filepath.Join(dir, "console.log"))
	if err != nil {
		return fail(err)
	}
	cmd := exec.Command(f.Bin, "--no-api", "--config-file", filepath.Join(dir, "vm.json"))
	cmd.Stdout, cmd.Stderr = console, console
	// Its own process group: a signal to the pool manager does not reach the
	// VMs, and Destroy can kill the whole group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		_ = console.Close()
		return fail(err)
	}
	f.mu.Lock()
	vm.cmd = cmd
	f.mu.Unlock()
	_ = os.WriteFile(filepath.Join(dir, "pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	go func() {
		_ = cmd.Wait() // reap; the VM ended (destroyed, crashed or rebooted)
		_ = console.Close()
		close(vm.done)
		f.forget(id, vm, dir)
	}()

	local := fmt.Sprintf("fcvsock://%s:%d", filepath.Join(dir, "v.sock"), f.port())
	bt := f.BootTimeout
	if bt <= 0 {
		bt = 30 * time.Second
	}
	hctx, cancel := context.WithTimeout(ctx, bt)
	defer cancel()
	if err := waitVMHealthy(hctx, local, vm.done); err != nil {
		return fail(fmt.Errorf("%w (console: %s)", err, filepath.Join(dir, "console.log")))
	}
	addr, ln, err := forwardTo(f.Advertise, local)
	if err != nil {
		return fail(err)
	}
	f.mu.Lock()
	vm.fwd = ln
	f.mu.Unlock()
	select {
	case <-vm.done: // exited between the health check and here
		return fail(errors.New("firecracker exited during create"))
	default:
	}
	return "tcp://" + addr, nil
}

// forget drops a VM whose process has exited without Destroy (killed,
// crashed, or its init exited). Reconciliation marks such a sandbox dead
// but never destroys it, because List no longer returns it; without this,
// its memory would count against MemBudgetMB forever and its forwarder
// and directory would leak. (A fault run on 2026-12-14 lost most of a
// node's capacity this way.)
func (f *Firecracker) forget(id string, vm *fcVM, dir string) {
	f.mu.Lock()
	if f.vms[id] != vm {
		f.mu.Unlock()
		return // Destroy already took it
	}
	delete(f.vms, id)
	ln := vm.fwd
	f.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	_ = os.RemoveAll(dir)
}

// waitVMHealthy is WaitHealthy that also gives up as soon as the VM exits.
func waitVMHealthy(ctx context.Context, addr string, done <-chan struct{}) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-done:
			cancel()
		case <-ctx.Done():
		}
	}()
	err := WaitHealthy(ctx, addr)
	select {
	case <-done:
		return errors.New("firecracker exited before sandboxd answered")
	default:
	}
	return err
}

// forwardTo listens on an ephemeral TCP port on host and relays each
// connection to a sandboxd address (here fcvsock://, which needs the
// vsock CONNECT handshake).
func forwardTo(host, target string) (string, net.Listener, error) {
	dial, _, err := sandboxd.ParseAddress(target)
	if err != nil {
		return "", nil, err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		return "", nil, err
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go relayWith(conn, func() (net.Conn, error) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				return dial(ctx)
			})
		}
	}()
	return ln.Addr().String(), ln, nil
}

// Destroy kills the VM's Firecracker process and removes its directory.
func (f *Firecracker) Destroy(_ context.Context, id string) error {
	f.mu.Lock()
	vm := f.vms[id]
	delete(f.vms, id)
	f.mu.Unlock()
	dir := filepath.Join(f.Dir, id)
	if vm != nil {
		if vm.fwd != nil {
			_ = vm.fwd.Close()
		}
		if vm.cmd != nil && vm.cmd.Process != nil {
			_ = syscall.Kill(-vm.cmd.Process.Pid, syscall.SIGKILL)
			select {
			case <-vm.done:
			case <-time.After(5 * time.Second):
			}
		}
	} else if b, err := os.ReadFile(filepath.Join(dir, "pid")); err == nil {
		// A VM from an earlier run of this agent id: kill it by its pid, but
		// only if that pid is still this VM's Firecracker (pids are reused).
		if pid, err := strconv.Atoi(string(b)); err == nil && pid > 1 {
			cl, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
			if strings.Contains(string(cl), filepath.Join(dir, "vm.json")) {
				_ = syscall.Kill(-pid, syscall.SIGKILL)
			}
		}
	}
	return os.RemoveAll(dir)
}

// List returns the ids of the VMs this backend owns: running ones, and
// directories left by earlier runs so reconciliation can remove them.
func (f *Firecracker) List(_ context.Context) ([]string, error) {
	ids := map[string]bool{}
	known := map[string]bool{}
	f.mu.Lock()
	for id, vm := range f.vms {
		known[id] = true
		select {
		case <-vm.done: // crashed: leave it out so reconciliation marks it dead
		default:
			ids[id] = true
		}
	}
	f.mu.Unlock()
	ents, err := os.ReadDir(f.Dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, e := range ents {
		if e.IsDir() && !known[e.Name()] {
			ids[e.Name()] = true
		}
	}
	out := make([]string, 0, len(ids))
	for id := range ids {
		out = append(out, id)
	}
	return out, nil
}
