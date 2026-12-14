// Command asi-worker runs assigned attempts.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/agent/codellm"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/cli"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/metrics"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/worker"
)

func main() {
	dsn := flag.String("dsn", cli.Env("ASI_DSN", ""), "Postgres DSN")
	id := flag.String("id", fmt.Sprintf("w-%s-%d", cli.Hostname(), os.Getpid()), "worker id")
	capacity := flag.Int("capacity", 64, "attempts run at once")
	metricsAddr := flag.String("metrics", "", "address for /metrics")
	llmRPS := flag.Float64("llm-rps", 0, "model gateway requests per second, shared by all tasks in this worker (0 = unlimited)")
	llmTPS := flag.Float64("llm-tps", 0, "model gateway tokens per second (prompt + completion), shared by all tasks (0 = unlimited)")
	llmRetries := flag.Int("llm-retries", 6, "retries per model call on 429, 5xx and connection errors before the attempt is an infra error")
	flag.Parse()
	log := cli.Logger("worker").With("worker", *id)
	ctx, stop := cli.SignalContext()
	defer stop()
	s, err := store.Open(ctx, *dsn, 16)
	if err != nil {
		log.Error("open store", "err", err)
		os.Exit(1)
	}
	defer s.Close()
	metrics.Serve(*metricsAddr)
	w := worker.New(s, worker.Config{ID: *id, Node: cli.Hostname(), Capacity: *capacity}, log)
	w.Agents["code_llm"] = codellm.New(*llmRPS, *llmTPS, *llmRetries)
	if err := w.Run(ctx); err != nil {
		log.Error("worker", "err", err)
		os.Exit(1)
	}
}
