// Command asi-tracegen generates synthetic episodes and records their
// observations on the local executor, producing a replayable trace file.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox/local"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/synth"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/trace"
)

func main() {
	n := flag.Int("n", 200, "number of episodes")
	out := flag.String("out", "traces/synth.jsonl", "output trace file")
	seed := flag.Int64("seed", 1, "random seed")
	python := flag.String("python", "python3", "python interpreter")
	medium := flag.Float64("medium", 0.20, "share of medium episodes")
	adv := flag.Float64("adversarial", 0.05, "share of adversarial episodes")
	unsafe := flag.Bool("unsafe-adversarial", false, "include memory hogs and fork bombs (only inside a VM or pod)")
	conc := flag.Int("concurrency", 4, "recording concurrency")
	flag.Parse()

	cfg := synth.DefaultConfig()
	cfg.Seed, cfg.Python, cfg.Medium, cfg.Adversarial = *seed, *python, *medium, *adv
	cfg.Short = 1 - *medium - *adv
	cfg.MemoryHog, cfg.ForkBomb = *unsafe, *unsafe
	eps := synth.Generate(*n, cfg)
	r := local.New("", *conc)
	if err := synth.Record(context.Background(), r, eps); err != nil {
		log.Fatal(err)
	}
	w, err := trace.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	for _, e := range eps {
		if err := w.Write(e); err != nil {
			log.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("wrote %d episodes to %s\n", len(eps), *out)
}
