package sandboxd_test

import (
	"context"
	"net"
	"net/http"
	"testing"

	"connectrpc.com/connect"

	sandboxdv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/conformance"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
)

func start(t *testing.T) (*sandboxd.Runner, string) {
	t.Helper()
	dir := t.TempDir()
	srv, err := sandboxd.New(sandboxd.Config{SessionDir: dir + "/work", RunBase: dir + "/runs", SandboxID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := sandboxd.NewHTTPServer(sandboxd.Handler(srv))
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() { _ = hs.Close() })
	r, err := sandboxd.NewRunner("tcp://" + ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return r, dir
}

func TestConformanceOverTCP(t *testing.T) {
	r, _ := start(t)
	conformance.Run(t, r, conformance.Config{HostSecretEnv: conformance.SecretEnv(t)})
}

func TestSessionWriteExecRead(t *testing.T) {
	r, dir := start(t)
	ctx := context.Background()
	if _, err := r.C.WriteFiles(ctx, connect.NewRequest(&sandboxdv1.WriteFilesRequest{Files: map[string][]byte{"src/x.txt": []byte("abc")}})); err != nil {
		t.Fatal(err)
	}
	ex, err := r.C.Exec(ctx, connect.NewRequest(&sandboxdv1.ExecRequest{Cmd: []string{"/bin/sh", "-c", "cat x.txt > y.txt; ln -s /etc/hosts esc"}, Cwd: "src"}))
	if err != nil || ex.Msg.Result.GetExitCode() != 0 {
		t.Fatalf("exec: %v %+v", err, ex)
	}
	rd, err := r.C.ReadFile(ctx, connect.NewRequest(&sandboxdv1.ReadFileRequest{Path: "src/y.txt"}))
	if err != nil || string(rd.Msg.Content) != "abc" {
		t.Fatalf("read: %v %+v", err, rd)
	}
	// A symlink planted by sandboxed code must not let ReadFile escape.
	if _, err := r.C.ReadFile(ctx, connect.NewRequest(&sandboxdv1.ReadFileRequest{Path: "src/esc"})); err == nil {
		t.Fatal("read through symlink allowed")
	}
	h, err := r.C.Health(ctx, connect.NewRequest(&sandboxdv1.HealthRequest{}))
	if err != nil || h.Msg.SandboxId != "test" {
		t.Fatalf("health: %v", err)
	}
	_ = dir
	_ = http.StatusOK
}
