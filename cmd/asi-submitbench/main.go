// Command asi-submitbench times run submission on its own: it builds n
// replay tasks from a trace file, submits them as one run into a fresh
// schema, and reports the submit time and the table sizes. It isolates the
// cost that the 50,000-task scale session paid before any task could start.
//
//	asi-submitbench --dsn "$DSN" --traces traces.jsonl.gz --tasks 10000 --reps 3 --out summary.json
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
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/trace"
)

type rep struct {
	SubmitS        float64 `json:"submit_s"`
	TasksPerS      float64 `json:"tasks_per_s"`
	TasksBytes     int64   `json:"tasks_table_bytes"`
	SpecsBytes     int64   `json:"task_specs_table_bytes"`
	DistinctSpecs  int64   `json:"distinct_specs_stored"`
	InlineSpecRows int64   `json:"tasks_with_inline_spec"`
}

func main() {
	dsn := flag.String("dsn", os.Getenv("ASI_DSN"), "Postgres DSN")
	traces := flag.String("traces", "", "trace file or directory")
	n := flag.Int("tasks", 10000, "tasks per run")
	reps := flag.Int("reps", 3, "repetitions, each in a fresh schema")
	out := flag.String("out", "", "write a JSON summary here")
	flag.Parse()
	if *dsn == "" || *traces == "" {
		log.Fatal("--dsn and --traces are required")
	}
	ctx := context.Background()
	var eps []trace.Episode
	var err error
	if st, e := os.Stat(*traces); e == nil && st.IsDir() {
		eps, err = trace.ReadDir(*traces)
	} else {
		eps, err = trace.ReadFile(*traces)
	}
	if err != nil {
		log.Fatal(err)
	}
	var results []rep
	for i := 0; i < *reps; i++ {
		r, err := once(ctx, *dsn, eps, *n)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("rep %d: %d tasks in %.2f s (%.0f tasks/s), tasks %d MB, task_specs %d MB, %d distinct specs, %d inline",
			i, *n, r.SubmitS, r.TasksPerS, r.TasksBytes>>20, r.SpecsBytes>>20, r.DistinctSpecs, r.InlineSpecRows)
		results = append(results, r)
	}
	if *out != "" {
		b, _ := json.MarshalIndent(map[string]any{"tasks": *n, "episodes": len(eps), "reps": results}, "", "  ")
		if err := os.WriteFile(*out, append(b, '\n'), 0o644); err != nil {
			log.Fatal(err)
		}
	}
}

func once(ctx context.Context, dsn string, eps []trace.Episode, n int) (rep, error) {
	var r rep
	schema := fmt.Sprintf("submitbench_%d", time.Now().UnixNano())
	boot, err := store.Open(ctx, dsn, 2)
	if err != nil {
		return r, err
	}
	defer boot.Close()
	if _, err := boot.Pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		return r, err
	}
	defer func() { _, _ = boot.Pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") }()
	sep := "?"
	for _, c := range dsn {
		if c == '?' {
			sep = "&"
		}
	}
	s, err := store.Open(ctx, dsn+sep+"search_path="+schema, 4)
	if err != nil {
		return r, err
	}
	defer s.Close()
	t0 := time.Now()
	if _, err := bench.Submit(ctx, s, "submitbench", "bench", "default", 0, eps, n, 0.2, "python3", 10, 5, 0, 0, 8, nil); err != nil {
		return r, err
	}
	r.SubmitS = time.Since(t0).Seconds()
	r.TasksPerS = float64(n) / r.SubmitS
	if err := s.Pool.QueryRow(ctx, `SELECT pg_total_relation_size('tasks')`).Scan(&r.TasksBytes); err != nil {
		return r, err
	}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE spec IS NOT NULL) FROM tasks`).Scan(&r.InlineSpecRows); err != nil {
		return r, err
	}
	// task_specs exists only once spec deduplication is in the schema.
	var has bool
	if err := s.Pool.QueryRow(ctx, `SELECT to_regclass('task_specs') IS NOT NULL`).Scan(&has); err != nil {
		return r, err
	}
	if has {
		if err := s.Pool.QueryRow(ctx, `SELECT pg_total_relation_size('task_specs'), (SELECT count(*) FROM task_specs)`).
			Scan(&r.SpecsBytes, &r.DistinctSpecs); err != nil {
			return r, err
		}
	}
	return r, nil
}
