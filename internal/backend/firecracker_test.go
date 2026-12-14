package backend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestFirecrackerConfig(t *testing.T) {
	f := &Firecracker{Kernel: "/k/vmlinux", Rootfs: "/k/rootfs.ext4", VCPUs: 2, MemoryMB: 384}
	b, err := f.vmConfig("sb-1")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Boot struct {
			Kernel string `json:"kernel_image_path"`
			Args   string `json:"boot_args"`
		} `json:"boot-source"`
		Drives []struct {
			Path     string `json:"path_on_host"`
			Root     bool   `json:"is_root_device"`
			ReadOnly bool   `json:"is_read_only"`
		} `json:"drives"`
		Machine struct {
			VCPUs int `json:"vcpu_count"`
			Mem   int `json:"mem_size_mib"`
		} `json:"machine-config"`
		Vsock struct {
			CID  int    `json:"guest_cid"`
			Path string `json:"uds_path"`
		} `json:"vsock"`
		Net any `json:"network-interfaces"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	switch {
	case len(cfg.Drives) != 1 || !cfg.Drives[0].Root || !cfg.Drives[0].ReadOnly:
		t.Errorf("root drive must be the only drive and read-only: %+v", cfg.Drives)
	case cfg.Net != nil:
		t.Error("VM has a network interface")
	case cfg.Machine.VCPUs != 2 || cfg.Machine.Mem != 384:
		t.Errorf("machine config %+v", cfg.Machine)
	case cfg.Vsock.Path != "v.sock" || cfg.Vsock.CID != 3:
		t.Errorf("vsock %+v", cfg.Vsock)
	}
	for _, want := range []string{" ro ", "init=/usr/local/bin/sandboxd -- --vm-init", "--listen vsock://:7000", "--user sandbox", "--id sb-1"} {
		if !strings.Contains(cfg.Boot.Args, want) {
			t.Errorf("boot args %q lack %q", cfg.Boot.Args, want)
		}
	}
}

func TestFirecrackerRefusesOverMemoryBudget(t *testing.T) {
	f := &Firecracker{Bin: "/nonexistent", Dir: t.TempDir(), MemoryMB: 512, MemBudgetMB: 1000}
	f.vms = map[string]*fcVM{"a": {done: make(chan struct{})}}
	_, err := f.Create(context.Background(), "b")
	if err == nil || !strings.Contains(err.Error(), "memory budget") {
		t.Fatalf("want a memory budget error, got %v", err)
	}
	if _, ok := f.vms["b"]; ok {
		t.Error("refused VM is still recorded")
	}
}

func TestFirecrackerVMThatExitsFailsFast(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs /bin/false")
	}
	dir := t.TempDir()
	f := &Firecracker{Bin: "/usr/bin/false", Dir: dir, BootTimeout: 20 * time.Second}
	if _, err := os.Stat(f.Bin); err != nil {
		f.Bin = "/bin/false"
	}
	start := time.Now()
	_, err := f.Create(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "exited before sandboxd answered") {
		t.Fatalf("want an early-exit error, got %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v; should fail as soon as the process exits", d)
	}
	if _, err := os.Stat(filepath.Join(dir, "x")); !os.IsNotExist(err) {
		t.Error("VM directory left behind")
	}
	ids, _ := f.List(context.Background())
	if len(ids) != 0 {
		t.Errorf("List after a failed create: %v", ids)
	}
}

func TestFirecrackerExitedVMsDoNotCountAgainstBudget(t *testing.T) {
	dead := make(chan struct{})
	close(dead)
	f := &Firecracker{Bin: "/nonexistent", Dir: t.TempDir(), MemoryMB: 512, MemBudgetMB: 1024}
	f.vms = map[string]*fcVM{"a": {done: make(chan struct{})}, "dead1": {done: dead}, "dead2": {done: dead}}
	_, err := f.Create(context.Background(), "b")
	if err == nil || strings.Contains(err.Error(), "memory budget") {
		t.Fatalf("exited VMs counted against the budget: %v", err)
	}
}

func TestFirecrackerForgetsExitedVM(t *testing.T) {
	f := &Firecracker{Dir: t.TempDir()}
	dir := filepath.Join(f.Dir, "x")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	vm := &fcVM{done: make(chan struct{}), fwd: ln}
	f.vms = map[string]*fcVM{"x": vm}
	close(vm.done)
	f.forget("x", vm, dir)
	if _, ok := f.vms["x"]; ok {
		t.Error("exited VM still in the table")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("directory left behind")
	}
	if c, err := net.Dial("tcp", ln.Addr().String()); err == nil {
		_ = c.Close()
		t.Error("forwarder still listening")
	}
	ids, _ := f.List(context.Background())
	if len(ids) != 0 {
		t.Errorf("List: %v", ids)
	}
	// A later Destroy (or a second forget) of the same id is harmless.
	if err := f.Destroy(context.Background(), "x"); err != nil {
		t.Error(err)
	}
	f.forget("x", vm, dir)
}

func TestFirecrackerAPI(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "api.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+string(b))
		if r.URL.Path == "/bad" {
			http.Error(w, `{"fault_message":"nope"}`, http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	ctx := context.Background()
	if err := fcAPI(ctx, sock, http.MethodPatch, "/vm", map[string]any{"state": "Paused"}); err != nil {
		t.Fatal(err)
	}
	if err := fcAPI(ctx, sock, http.MethodPut, "/bad", map[string]any{}); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("want the API's error message, got %v", err)
	}
	if len(got) < 1 || got[0] != `PATCH /vm {"state":"Paused"}` {
		t.Errorf("requests: %q", got)
	}
}

func TestFirecrackerListSkipsSnapshotDirs(t *testing.T) {
	f := &Firecracker{Dir: t.TempDir()}
	for _, d := range []string{"_snap", "_template", "sb-1"} {
		if err := os.MkdirAll(filepath.Join(f.Dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := f.List(context.Background())
	if err != nil || len(ids) != 1 || ids[0] != "sb-1" {
		t.Fatalf("List = %v, %v; want only sb-1", ids, err)
	}
}
