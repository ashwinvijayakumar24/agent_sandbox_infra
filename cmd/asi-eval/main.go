// Command asi-eval runs a benchmark evaluation through asi and reports it
// (docs/PLAN.md milestone M5).
//
//	asi-eval run [flags] spec.json     submit, wait, report, write a run folder
//	asi-eval report --run <id> [--out eval_report.json]
//	asi-eval compare --run <id> --rl <per_item_eval_id.jsonl> [--out eval_compare.json]
//
// compare is the M5 eval-match check: it puts asi's pass@1 next to the RL
// repo's evaluate_checkpoint result for the same split (its per-item file),
// with both bootstrap CIs and a paired CI on the difference.
//
// The spec format is internal/eval.Spec; docs/eval_mode.md has an example.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/bench"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/cli"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/eval"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

func usage() {
	fmt.Fprintln(os.Stderr, "usage: asi-eval run [flags] spec.json | asi-eval report --run <id> [--out file] | asi-eval compare --run <id> --rl per_item.jsonl")
	os.Exit(2)
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "run":
		run(os.Args[2:])
	case "report":
		report(os.Args[2:])
	case "compare":
		compare(os.Args[2:])
	default:
		usage()
	}
}

func open(ctx context.Context, dsn string) *store.Store {
	s, err := store.Open(ctx, dsn, 4)
	if err != nil {
		log.Fatal(err)
	}
	return s
}

func run(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	dsn := fs.String("dsn", cli.Env("ASI_DSN", ""), "Postgres DSN")
	runs := fs.String("runs", "benchmarks/runs", "where run folders go ('' = do not record)")
	timeout := fs.Duration("timeout", 12*time.Hour, "give up waiting after this long")
	submitOnly := fs.Bool("submit-only", false, "submit and print the run id without waiting")
	dry := fs.Bool("dry-run", false, "load and check the spec, print the task count, submit nothing")
	_ = fs.Parse(args)
	if fs.NArg() != 1 {
		usage()
	}
	sp, rows, err := eval.LoadSpec(fs.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("%s: %d problems from %s (%d rows, sha256 ok), %d tasks", sp.Name, len(rows), sp.Resolved.SourcePath,
		sp.Resolved.SourceRows, sp.Resolved.Tasks)
	if *dry {
		return
	}
	ctx := context.Background()
	s := open(ctx, *dsn)
	defer s.Close()
	runID, created, err := eval.Submit(ctx, s, sp, rows)
	if err != nil {
		log.Fatal(err)
	}
	if created {
		log.Printf("submitted %s", runID)
	} else {
		log.Printf("client_request_id seen before: following existing run %s", runID)
	}
	if *submitOnly {
		fmt.Println(runID)
		return
	}
	if err := bench.Wait(ctx, s, runID, time.Now().Add(*timeout), log.Printf); err != nil {
		log.Print(err)
	}
	rep, eps, err := build(ctx, s, runID)
	if err != nil {
		log.Fatal(err)
	}
	rep.Print(os.Stdout)
	if *runs == "" {
		return
	}
	sum, err := bench.Summarize(ctx, s, runID)
	if err != nil {
		log.Fatal(err)
	}
	dir, err := bench.WriteRunFolder(ctx, s, *runs, sp.Name, sp, sum)
	if err != nil {
		log.Fatal(err)
	}
	if err := writeJSON(filepath.Join(dir, "eval_report.json"), rep); err != nil {
		log.Fatal(err)
	}
	if err := writeEpisodes(ctx, s, runID, filepath.Join(dir, "raw", "episodes.jsonl"), eps); err != nil {
		log.Fatal(err)
	}
	fmt.Println("run folder:", dir)
}

func report(args []string) {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	dsn := fs.String("dsn", cli.Env("ASI_DSN", ""), "Postgres DSN")
	runID := fs.String("run", "", "run id")
	out := fs.String("out", "eval_report.json", "where to write the report ('' = do not write)")
	_ = fs.Parse(args)
	if *runID == "" {
		usage()
	}
	ctx := context.Background()
	s := open(ctx, *dsn)
	defer s.Close()
	rep, _, err := build(ctx, s, *runID)
	if err != nil {
		log.Fatal(err)
	}
	rep.Print(os.Stdout)
	if *out != "" {
		if err := writeJSON(*out, rep); err != nil {
			log.Fatal(err)
		}
		fmt.Println("wrote", *out)
	}
}

func compare(args []string) {
	fs := flag.NewFlagSet("compare", flag.ExitOnError)
	dsn := fs.String("dsn", cli.Env("ASI_DSN", ""), "Postgres DSN")
	runID := fs.String("run", "", "asi run id")
	rlItems := fs.String("rl", "", "the RL repo's eval_code/<checkpoint>/per_item_<split>.jsonl")
	out := fs.String("out", "eval_compare.json", "where to write the comparison ('' = do not write)")
	_ = fs.Parse(args)
	if *runID == "" || *rlItems == "" {
		usage()
	}
	rl, err := eval.ReadRLItems(*rlItems)
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	s := open(ctx, *dsn)
	defer s.Close()
	sp, err := eval.RunSpec(ctx, s, *runID)
	if err != nil {
		log.Fatal(err)
	}
	eps, err := eval.LoadEpisodes(ctx, s, *runID)
	if err != nil {
		log.Fatal(err)
	}
	nBoot := sp.Benchmark.NBoot
	if nBoot <= 0 {
		nBoot = 1000
	}
	c := eval.Compare(rl, eval.PerItem(eps), nBoot, uint64(sp.Benchmark.Seed))
	c.Print(os.Stdout)
	if *out != "" {
		if err := writeJSON(*out, c); err != nil {
			log.Fatal(err)
		}
		fmt.Println("wrote", *out)
	}
}

// build computes the report for a run, using the bootstrap settings and
// labels from the spec it was submitted with.
func build(ctx context.Context, s *store.Store, runID string) (eval.Report, []eval.Episode, error) {
	sp, err := eval.RunSpec(ctx, s, runID)
	if err != nil {
		return eval.Report{}, nil, fmt.Errorf("run %s: %w", runID, err)
	}
	eps, err := eval.LoadEpisodes(ctx, s, runID)
	if err != nil {
		return eval.Report{}, nil, err
	}
	nBoot := sp.Benchmark.NBoot
	if nBoot <= 0 {
		nBoot = 1000
	}
	rep := eval.Compute(runID, eps, nBoot, uint64(sp.Benchmark.Seed))
	rep.Name, rep.Model, rep.Split = sp.Name, sp.Agent.Model.Name, sp.Benchmark.Split
	return rep, eps, nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// writeEpisodes stores every task's full output (transcripts included).
func writeEpisodes(ctx context.Context, s *store.Store, runID, path string, eps []eval.Episode) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	res, err := s.ResultsAfter(ctx, runID, 0, len(eps)+1)
	if err != nil {
		return err
	}
	out := map[string]json.RawMessage{}
	for _, r := range res {
		out[r.TaskID] = r.Output
	}
	enc := json.NewEncoder(f)
	for _, e := range eps {
		if err := enc.Encode(map[string]any{"task_id": e.TaskID, "state": e.State, "problem_id": e.ProblemID,
			"kind": e.Kind, "sample": e.Sample, "error": e.Error, "output": out[e.TaskID]}); err != nil {
			return err
		}
	}
	return f.Close()
}
