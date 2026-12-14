// Command asi-k8s-chaos is the M8 fault test on Kubernetes. It submits a
// replay run to a control plane running in the cluster (scripts/kind), and
// while the run is in flight it deletes a fraction of the sandbox pods
// (warm and claimed alike) every --kill-every. When the run finishes it
// checks that every task is terminal with exactly one result, and writes a
// benchmark run folder with the fault log.
//
//	asi-k8s-chaos --traces synth.jsonl --tasks 1000 --kill-fraction 0.2 --kill-every 10s
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"

	v1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/api/k8s/v1alpha1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/backend/kube"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/bench"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/cli"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

type cfg struct {
	Name         string        `json:"name"`
	Traces       string        `json:"traces"`
	Tasks        int           `json:"tasks"`
	Context      string        `json:"kube_context"`
	Namespace    string        `json:"namespace"`
	Pool         string        `json:"pool"`
	KillFraction float64       `json:"kill_fraction"`
	KillEvery    time.Duration `json:"kill_every"`
	KillStart    time.Duration `json:"kill_start"`
	LatencyScale float64       `json:"latency_scale"`
	HeartbeatS   float64       `json:"heartbeat_s"`
	InfraRetries int           `json:"infra_retries"`
	Seed         int64         `json:"seed"`
	Note         string        `json:"note"`
}

type fault struct {
	At      float64  `json:"t_s"`
	Total   int      `json:"pods_total"`
	Claimed int      `json:"pods_claimed"`
	Deleted []string `json:"deleted"`
	// DeletedClaimed counts deleted pods that held a sandbox at the time.
	DeletedClaimed int `json:"deleted_claimed"`
}

func main() {
	var c cfg
	dsn := flag.String("dsn", cli.Env("ASI_DSN", ""), "Postgres DSN of the control plane")
	flag.StringVar(&c.Name, "name", "m8_k8s_chaos", "run name")
	flag.StringVar(&c.Traces, "traces", "", "trace file or directory")
	flag.IntVar(&c.Tasks, "tasks", 1000, "tasks")
	flag.StringVar(&c.Context, "context", "kind-asi", "kubeconfig context")
	flag.StringVar(&c.Namespace, "namespace", "asi", "namespace of the SandboxPool")
	flag.StringVar(&c.Pool, "pool", "default", "SandboxPool (and asi pool) name")
	flag.Float64Var(&c.KillFraction, "kill-fraction", 0.2, "share of sandbox pods deleted per round")
	flag.DurationVar(&c.KillEvery, "kill-every", 10*time.Second, "time between rounds")
	flag.DurationVar(&c.KillStart, "kill-start", 5*time.Second, "first round after submission")
	flag.Float64Var(&c.LatencyScale, "latency-scale", 0.2, "model latency multiplier")
	flag.Float64Var(&c.HeartbeatS, "heartbeat-s", 6, "lease length")
	flag.IntVar(&c.InfraRetries, "infra-retries", 8, "infra retries per task")
	flag.Int64Var(&c.Seed, "seed", 1, "random seed")
	flag.StringVar(&c.Note, "note", "", "free-text note stored in config.json")
	runs := flag.String("runs", "benchmarks/runs", "where run folders go ('' = do not record)")
	timeout := flag.Duration("timeout", 30*time.Minute, "give up after this long")
	flag.Parse()
	rng := rand.New(rand.NewSource(c.Seed))
	ctx := context.Background()

	rc, err := config.GetConfigWithContext(c.Context)
	if err != nil {
		log.Fatal(err)
	}
	kc, err := kube.NewClient(rc)
	if err != nil {
		log.Fatal(err)
	}
	s, err := store.Open(ctx, *dsn, 4)
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	eps, err := bench.LoadTraces(c.Traces)
	if err != nil {
		log.Fatal(err)
	}
	spec, _ := json.Marshal(c)
	runID, err := bench.Submit(ctx, s, c.Name, "chaos", c.Pool, 0, eps, c.Tasks, c.LatencyScale, "python3", c.HeartbeatS, c.InfraRetries, 0, 0, 8, spec)
	if err != nil {
		log.Fatal(err)
	}
	start := time.Now()
	log.Printf("submitted %s (%d tasks)", runID, c.Tasks)

	var mu sync.Mutex
	var faults []fault
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		next := time.After(c.KillStart)
		for {
			select {
			case <-done:
				return
			case <-next:
			}
			next = time.After(c.KillEvery)
			var pods corev1.PodList
			if err := kc.List(ctx, &pods, client.InNamespace(c.Namespace), client.MatchingLabels{v1.LabelPool: c.Pool}); err != nil {
				log.Printf("list pods: %v", err)
				continue
			}
			var live []corev1.Pod
			claimed := 0
			for _, p := range pods.Items {
				if p.DeletionTimestamp == nil {
					live = append(live, p)
					if p.Labels[v1.LabelSandbox] != "" {
						claimed++
					}
				}
			}
			n := int(math.Ceil(c.KillFraction * float64(len(live))))
			rng.Shuffle(len(live), func(i, j int) { live[i], live[j] = live[j], live[i] })
			f := fault{At: time.Since(start).Seconds(), Total: len(live), Claimed: claimed}
			for _, p := range live[:n] {
				err := kc.Delete(ctx, &p, client.GracePeriodSeconds(0))
				if err != nil && !apierrors.IsNotFound(err) {
					log.Printf("delete %s: %v", p.Name, err)
					continue
				}
				f.Deleted = append(f.Deleted, p.Name)
				if p.Labels[v1.LabelSandbox] != "" {
					f.DeletedClaimed++
				}
			}
			log.Printf("FAULT deleted %d of %d sandbox pods (%d claimed)", len(f.Deleted), f.Total, f.DeletedClaimed)
			mu.Lock()
			faults = append(faults, f)
			mu.Unlock()
		}
	}()

	werr := bench.Wait(ctx, s, runID, time.Now().Add(*timeout), log.Printf)
	close(done)
	wg.Wait()
	sum, err := bench.Summarize(ctx, s, runID)
	if err != nil {
		log.Fatal(err)
	}
	sum.Extra = map[string]float64{"kill_rounds": float64(len(faults))}
	for _, f := range faults {
		sum.Extra["pods_deleted"] += float64(len(f.Deleted))
		sum.Extra["pods_deleted_claimed"] += float64(f.DeletedClaimed)
	}
	var lost, failed int
	_ = s.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE a.state='LOST'), count(*) FILTER (WHERE a.state IN ('LOST','INFRA_FAILED'))
		FROM attempts a JOIN tasks t ON t.id = a.task_id WHERE t.run_id = $1`, runID).Scan(&lost, &failed)
	sum.Extra["attempts_lost"] = float64(lost)
	sum.Extra["attempts_failed_infra_or_lost"] = float64(failed)

	b, _ := json.MarshalIndent(sum, "", "  ")
	fmt.Println(string(b))
	if *runs != "" {
		dir, err := bench.WriteRunFolder(ctx, s, *runs, c.Name, c, sum)
		if err != nil {
			log.Fatal(err)
		}
		fb, _ := json.MarshalIndent(faults, "", " ")
		_ = os.WriteFile(filepath.Join(dir, "raw", "faults.json"), fb, 0o644)
		fmt.Println("run folder:", dir)
	}
	if werr != nil || !sum.Pass {
		log.Printf("FAILED: wait=%v pass=%v", werr, sum.Pass)
		os.Exit(2)
	}
}
