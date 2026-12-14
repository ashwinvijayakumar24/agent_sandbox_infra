// Command asi-api serves RunService (submit, get, stream results, cancel)
// over HTTP/1.1 and h2c, for Connect, gRPC and gRPC-Web clients.
package main

import (
	"context"
	"flag"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/run/v1/runv1connect"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandbox/v1/sandboxv1connect"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/api"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/cli"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/metrics"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

func main() {
	dsn := flag.String("dsn", cli.Env("ASI_DSN", ""), "Postgres DSN")
	listen := flag.String("listen", "127.0.0.1:18080", "address to serve RunService on")
	maxTasks := flag.Int("max-tasks", 100000, "largest accepted run")
	migrate := flag.Bool("migrate", true, "apply database migrations at startup")
	metricsAddr := flag.String("metrics", "", "address for /metrics")
	pool := flag.String("pool", "default", "default sandbox pool for SandboxService")
	flag.Parse()
	log := cli.Logger("api")
	ctx, stop := cli.SignalContext()
	defer stop()
	s, err := store.Open(ctx, *dsn, 16)
	if err != nil {
		log.Error("open store", "err", err)
		os.Exit(1)
	}
	defer s.Close()
	if *migrate {
		if err := s.Migrate(ctx); err != nil {
			log.Error("migrate", "err", err)
			os.Exit(1)
		}
	}
	metrics.Serve(*metricsAddr)
	mux := http.NewServeMux()
	path, h := runv1connect.NewRunServiceHandler(&api.Server{S: s, MaxTasks: *maxTasks})
	mux.Handle(path, h)
	spath, sh := sandboxv1connect.NewSandboxServiceHandler(&api.SandboxServer{S: s, DefaultPool: *pool})
	mux.Handle(spath, sh)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	srv := sandboxd.NewHTTPServer(mux)
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Error("listen", "err", err)
		os.Exit(1)
	}
	log.Info("serving", "addr", ln.Addr().String())
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}
