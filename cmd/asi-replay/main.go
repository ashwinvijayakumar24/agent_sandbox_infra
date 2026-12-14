// Command asi-replay replays recorded traces against an executor and writes a
// benchmark run folder with the report.
//
//	asi-replay --executor=local --traces traces/ --concurrency 8 --latency-scale 0
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/benchrec"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/replay"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox/local"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/trace"
)

type config struct {
	Executor     string  `json:"executor"`
	Traces       string  `json:"traces"`
	Limit        int     `json:"limit"`
	Concurrency  int     `json:"concurrency"`
	LatencyScale float64 `json:"latency_scale"`
	Python       string  `json:"python"`
	Name         string  `json:"name"`
}

func main() {
	var c config
	flag.StringVar(&c.Executor, "executor", "local", "executor: local, or sandboxd=ADDR (e.g. sandboxd=tcp://127.0.0.1:17000)")
	flag.StringVar(&c.Traces, "traces", "traces", "trace file or directory")
	flag.IntVar(&c.Limit, "limit", 0, "replay at most this many episodes (0 = all)")
	flag.IntVar(&c.Concurrency, "concurrency", 8, "episodes in flight")
	flag.Float64Var(&c.LatencyScale, "latency-scale", 0, "model latency multiplier")
	flag.StringVar(&c.Python, "python", "python3", "interpreter that replaces recorded python paths")
	flag.StringVar(&c.Name, "name", "replay", "run name used in the folder name")
	runs := flag.String("runs", "benchmarks/runs", "where run folders go ('' = do not record)")
	flag.Parse()

	var eps []trace.Episode
	var err error
	if st, e := os.Stat(c.Traces); e == nil && !st.IsDir() {
		eps, err = trace.ReadFile(c.Traces)
	} else {
		eps, err = trace.ReadDir(c.Traces)
	}
	if err != nil {
		log.Fatal(err)
	}
	if c.Limit > 0 && len(eps) > c.Limit {
		eps = eps[:c.Limit]
	}
	if len(eps) == 0 {
		log.Fatal("no episodes found")
	}

	var r sandbox.Runner
	switch {
	case c.Executor == "local":
		r = local.New("", c.Concurrency*2)
	case strings.HasPrefix(c.Executor, "sandboxd="):
		r, err = sandboxd.NewRunner(strings.TrimPrefix(c.Executor, "sandboxd="))
		if err != nil {
			log.Fatal(err)
		}
	default:
		log.Fatalf("unknown executor %q", c.Executor)
	}

	var run *benchrec.Run
	if *runs != "" {
		run, _, err = benchrec.New(*runs, c.Name, c)
		if err != nil {
			log.Fatal(err)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var raw *json.Encoder
	if run != nil {
		f, err := os.Create(run.Dir + "/raw/episodes.jsonl")
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		raw = json.NewEncoder(f)
	}
	done := 0
	start := time.Now()
	res := replay.All(ctx, r, eps, c.Concurrency, replay.Options{LatencyScale: c.LatencyScale, Python: c.Python}, func(er replay.EpisodeResult) {
		done++
		if raw != nil {
			_ = raw.Encode(er)
		}
		if done%50 == 0 {
			log.Printf("%d/%d episodes", done, len(eps))
		}
	})
	rep := replay.Summarize(res, time.Since(start))
	b, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(b))
	if run != nil {
		if err := run.WriteJSON("summary.json", rep); err != nil {
			log.Fatal(err)
		}
		fmt.Println("run folder:", run.Dir)
	}
	if rep.Errors > 0 || rep.Mismatches > 0 {
		os.Exit(2)
	}
}
