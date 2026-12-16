// Command asi-bench submits a replay run through the store, waits for it to
// finish, checks the exactly-once guarantees, and writes a benchmark run
// folder (docs/PLAN.md section 5).
//
//	asi-bench --traces traces/synth.jsonl --tasks 1000 --pool default --name m2_bench
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/bench"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/cli"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

type config struct {
	Name         string  `json:"name"`
	Traces       string  `json:"traces"`
	Tasks        int     `json:"tasks"`
	Pool         string  `json:"pool"`
	Tenant       string  `json:"tenant"`
	Priority     int     `json:"priority"`
	LatencyScale float64 `json:"latency_scale"`
	Python       string  `json:"python"`
	HeartbeatS   float64 `json:"heartbeat_s"`
	InfraRetries int     `json:"infra_retries"`
	MaxConc      int     `json:"max_concurrent"`
	ReuseMax     int     `json:"reuse_max"`
	Recheck      int     `json:"recheck"`
	Rate         float64 `json:"arrival_rate_per_s"`
	Note         string  `json:"note"`
}

func main() {
	var c config
	dsn := flag.String("dsn", cli.Env("ASI_DSN", ""), "Postgres DSN")
	flag.StringVar(&c.Name, "name", "bench", "run name")
	flag.StringVar(&c.Traces, "traces", "", "trace file or directory")
	flag.IntVar(&c.Tasks, "tasks", 1000, "tasks to submit (episodes are cycled)")
	flag.StringVar(&c.Pool, "pool", "default", "sandbox pool")
	flag.StringVar(&c.Tenant, "tenant", "bench", "tenant")
	flag.IntVar(&c.Priority, "priority", 0, "priority")
	flag.Float64Var(&c.LatencyScale, "latency-scale", 0, "model latency multiplier")
	flag.StringVar(&c.Python, "python", "python3", "interpreter replacing recorded python paths")
	flag.Float64Var(&c.HeartbeatS, "heartbeat-s", 6, "lease length")
	flag.IntVar(&c.InfraRetries, "infra-retries", 5, "infra retry budget per task")
	flag.IntVar(&c.MaxConc, "max-concurrent", 0, "per-run concurrency cap")
	flag.IntVar(&c.Recheck, "recheck", 8, "reruns of a mismatching step to classify nondeterministic programs")
	flag.IntVar(&c.ReuseMax, "reuse-max", 0, "in-run reuse: tasks one sandbox may serve (0 = fresh sandbox per task)")
	flag.Float64Var(&c.Rate, "rate", 0, "open-loop arrivals: submit tasks at this many per second (0 = all at once)")
	flag.StringVar(&c.Note, "note", "", "free-text note stored in config.json")
	runs := flag.String("runs", "benchmarks/runs", "where run folders go ('' = do not record)")
	timeout := flag.Duration("timeout", 2*time.Hour, "give up after this long")
	submitOnly := flag.Bool("submit-only", false, "submit and print the run id without waiting")
	streamAPI := flag.String("stream-api", "", "also follow results through asi-api at this URL (http://host:port), reconnecting on errors, and check each arrives exactly once")
	waitRun := flag.String("wait", "", "do not submit; wait for this run id and report")
	flag.Parse()

	ctx := context.Background()
	s, err := store.Open(ctx, *dsn, 4)
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	runID := *waitRun
	if runID == "" {
		eps, err := bench.LoadTraces(c.Traces)
		if err != nil {
			log.Fatal(err)
		}
		spec, _ := json.Marshal(c)
		runID, err = bench.SubmitAt(ctx, s, c.Name, c.Tenant, c.Pool, c.Priority, eps, c.Tasks, c.LatencyScale, c.Python, c.HeartbeatS, c.InfraRetries, c.MaxConc, c.ReuseMax, c.Recheck, spec, c.Rate)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("submitted %s with %d tasks", runID, c.Tasks)
		if *submitOnly {
			fmt.Println(runID)
			return
		}
	}
	var stream *bench.StreamStats
	streamDone := make(chan struct{})
	if *streamAPI != "" {
		sctx, scancel := context.WithTimeout(ctx, *timeout+time.Minute)
		defer scancel()
		go func() {
			defer close(streamDone)
			st := bench.Follow(sctx, *streamAPI, runID, c.Tasks)
			stream = &st
		}()
	} else {
		close(streamDone)
	}
	if err := bench.Wait(ctx, s, runID, time.Now().Add(*timeout), log.Printf); err != nil {
		log.Print(err)
	}
	select {
	case <-streamDone:
	case <-time.After(30 * time.Second):
		log.Print("stream consumer did not finish within 30 s of the run")
	}
	sum, err := bench.Summarize(ctx, s, runID)
	if err != nil {
		log.Fatal(err)
	}
	if stream != nil {
		sum.Stream = stream
		if !stream.Complete || stream.Duplicates > 0 {
			sum.Pass = false
		}
	}
	b, _ := json.MarshalIndent(sum, "", "  ")
	fmt.Println(string(b))
	if *runs != "" {
		dir, err := bench.WriteRunFolder(ctx, s, *runs, c.Name, c, sum)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println("run folder:", dir)
	}
	if !sum.Pass {
		os.Exit(2)
	}
}
