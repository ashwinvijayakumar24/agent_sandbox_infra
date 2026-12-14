// Command asi-scheduler runs the leader-elected scheduler. Run two for a
// standby: the second waits on the Postgres advisory lock.
package main

import (
	"flag"
	"os"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/cli"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/metrics"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/scheduler"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

func main() {
	dsn := flag.String("dsn", cli.Env("ASI_DSN", ""), "Postgres DSN")
	tick := flag.Duration("tick", 50*time.Millisecond, "scheduling period")
	agentStale := flag.Duration("agent-stale", 10*time.Second, "declare a node agent dead after this long without a heartbeat")
	workerStale := flag.Duration("worker-stale", 10*time.Second, "stop assigning to a worker after this long without a heartbeat")
	metricsAddr := flag.String("metrics", "", "address for /metrics")
	reserve := flag.Int("reserve-warm", 0, "warm sandboxes per pool that batch-priority tasks may not take")
	flag.Parse()
	log := cli.Logger("scheduler")
	ctx, stop := cli.SignalContext()
	defer stop()
	s, err := store.Open(ctx, *dsn, 8)
	if err != nil {
		log.Error("open store", "err", err)
		os.Exit(1)
	}
	defer s.Close()
	metrics.Serve(*metricsAddr)
	sch := &scheduler.Scheduler{S: s, Log: log, Cfg: scheduler.Config{DSN: *dsn, Tick: *tick, AgentStale: *agentStale, WorkerStale: *workerStale, ReserveWarm: *reserve}}
	_ = sch.Run(ctx)
}
