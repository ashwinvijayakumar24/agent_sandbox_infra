// Command asi-chaos is the M2 fault test. It launches a full control plane
// as separate processes (two schedulers, pool managers on the process or
// container backend, workers), submits a replay run, and while it runs:
//
//   - kill -9s a random worker every --kill-worker-every (restarted after 1 s),
//   - kill -9s the scheduler leader once at --kill-leader-at,
//   - kill -9s random sandboxd processes every --kill-sandbox-every,
//   - kill -9s one pool manager once at --kill-poolmgr-at (a node agent loss).
//
// When the run finishes it checks that every task is terminal with exactly
// one result, and writes a benchmark run folder with the fault log.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/bench"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/cli"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

type config struct {
	Name             string        `json:"name"`
	Traces           string        `json:"traces"`
	Tasks            int           `json:"tasks"`
	Workers          int           `json:"workers"`
	Capacity         int           `json:"worker_capacity"`
	PoolMgrs         int           `json:"pool_managers"`
	Target           int           `json:"warm_target_per_manager"`
	Backend          string        `json:"backend"`
	LatencyScale     float64       `json:"latency_scale"`
	HeartbeatS       float64       `json:"heartbeat_s"`
	InfraRetries     int           `json:"infra_retries"`
	KillWorkerEvery  time.Duration `json:"kill_worker_every"`
	KillLeaderAt     time.Duration `json:"kill_leader_at"`
	KillSandboxEvery time.Duration `json:"kill_sandbox_every"`
	KillPoolMgrAt    time.Duration `json:"kill_poolmgr_at"`
	Seed             int64         `json:"seed"`
}

type proc struct {
	name string
	args []string
	cmd  *exec.Cmd
	port int
}

type fault struct {
	At     float64 `json:"t_s"`
	Kind   string  `json:"kind"`
	Target string  `json:"target"`
}

type cluster struct {
	bin, logDir, dsn string
	mu               sync.Mutex
	procs            map[string]*proc
	faults           []fault
	start            time.Time
}

func (c *cluster) launch(name string, port int, args ...string) {
	logf, _ := os.Create(filepath.Join(c.logDir, name+".log"))
	cmd := exec.Command(filepath.Join(c.bin, strings.SplitN(name, "#", 2)[0]), args...)
	cmd.Env = append(os.Environ(), "ASI_DSN="+c.dsn)
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		log.Fatalf("start %s: %v", name, err)
	}
	go func() { _ = cmd.Wait(); _ = logf.Close() }()
	c.mu.Lock()
	c.procs[name] = &proc{name: name, args: args, cmd: cmd, port: port}
	c.mu.Unlock()
}

func (c *cluster) kill(name, kind string) *proc {
	c.mu.Lock()
	p := c.procs[name]
	c.mu.Unlock()
	if p == nil {
		return nil
	}
	_ = p.cmd.Process.Signal(syscall.SIGKILL)
	c.record(kind, name)
	return p
}

func (c *cluster) record(kind, target string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.faults = append(c.faults, fault{At: time.Since(c.start).Seconds(), Kind: kind, Target: target})
	log.Printf("FAULT %s %s", kind, target)
}

func (c *cluster) names(prefix string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for n := range c.procs {
		if strings.HasPrefix(n, prefix) {
			out = append(out, n)
		}
	}
	return out
}

func isLeader(port int) bool {
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/metrics", port))
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "asi_sched_is_leader 1") {
			return true
		}
	}
	return false
}

func main() {
	var c config
	dsn := flag.String("dsn", cli.Env("ASI_DSN", ""), "Postgres DSN (a dedicated database; it is wiped)")
	bin := flag.String("bin", "bin", "directory with the asi binaries")
	flag.StringVar(&c.Name, "name", "m2_chaos", "run name")
	flag.StringVar(&c.Traces, "traces", "", "trace file or directory")
	flag.IntVar(&c.Tasks, "tasks", 1000, "tasks")
	flag.IntVar(&c.Workers, "workers", 4, "worker processes")
	flag.IntVar(&c.Capacity, "capacity", 16, "attempts per worker")
	flag.IntVar(&c.PoolMgrs, "poolmgrs", 2, "pool manager processes")
	flag.IntVar(&c.Target, "target", 24, "warm sandboxes per pool manager")
	flag.StringVar(&c.Backend, "backend", "process", "process | docker | podman")
	flag.Float64Var(&c.LatencyScale, "latency-scale", 0.2, "model latency multiplier")
	flag.Float64Var(&c.HeartbeatS, "heartbeat-s", 3, "lease length")
	flag.IntVar(&c.InfraRetries, "infra-retries", 8, "infra retries per task")
	flag.DurationVar(&c.KillWorkerEvery, "kill-worker-every", 10*time.Second, "0 disables")
	flag.DurationVar(&c.KillLeaderAt, "kill-leader-at", 20*time.Second, "0 disables")
	flag.DurationVar(&c.KillSandboxEvery, "kill-sandbox-every", 7*time.Second, "0 disables (process backend only)")
	flag.DurationVar(&c.KillPoolMgrAt, "kill-poolmgr-at", 35*time.Second, "0 disables")
	flag.Int64Var(&c.Seed, "seed", 1, "random seed")
	runs := flag.String("runs", "benchmarks/runs", "where run folders go ('' = do not record)")
	timeout := flag.Duration("timeout", 30*time.Minute, "give up after this long")
	flag.Parse()
	rng := rand.New(rand.NewSource(c.Seed))
	ctx := context.Background()

	s, err := store.Open(ctx, *dsn, 4)
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Pool.Exec(ctx, `TRUNCATE runs, tenants, tasks, task_specs, workers, agents, sandboxes, attempts, results, rejected_commits CASCADE`); err != nil {
		log.Fatal(err)
	}
	eps, err := bench.LoadTraces(c.Traces)
	if err != nil {
		log.Fatal(err)
	}
	logDir, _ := os.MkdirTemp("", "asi-chaos-")
	cl := &cluster{bin: *bin, logDir: logDir, dsn: *dsn, procs: map[string]*proc{}, start: time.Now()}
	log.Printf("component logs in %s", logDir)

	for i := 0; i < 2; i++ {
		port := 19100 + i
		cl.launch(fmt.Sprintf("asi-scheduler#%d", i), port, "--metrics", fmt.Sprintf("127.0.0.1:%d", port), "--agent-stale", "6s", "--worker-stale", "5s")
	}
	poolArgs := func(i int) []string {
		return []string{"--backend", c.Backend, "--target", fmt.Sprint(c.Target), "--max-creating", "8",
			"--id", fmt.Sprintf("ag-chaos-%d-%d", i, time.Now().UnixNano()), "--dir", filepath.Join(logDir, "pool")}
	}
	for i := 0; i < c.PoolMgrs; i++ {
		cl.launch(fmt.Sprintf("asi-poolmgr#%d", i), 0, poolArgs(i)...)
	}
	workerArgs := func(i int) []string {
		return []string{"--capacity", fmt.Sprint(c.Capacity), "--id", fmt.Sprintf("w-chaos-%d-%d", i, time.Now().UnixNano())}
	}
	for i := 0; i < c.Workers; i++ {
		cl.launch(fmt.Sprintf("asi-worker#%d", i), 0, workerArgs(i)...)
	}
	time.Sleep(3 * time.Second)
	spec, _ := json.Marshal(c)
	runID, err := bench.Submit(ctx, s, c.Name, "chaos", "default", 0, eps, c.Tasks, c.LatencyScale, "python3", c.HeartbeatS, c.InfraRetries, 0, 0, 8, spec)
	if err != nil {
		log.Fatal(err)
	}
	cl.start = time.Now()
	log.Printf("submitted %s (%d tasks)", runID, c.Tasks)

	done := make(chan struct{})
	var wg sync.WaitGroup
	every := func(d time.Duration, f func()) {
		if d <= 0 {
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := time.NewTicker(d)
			defer t.Stop()
			for {
				select {
				case <-done:
					return
				case <-t.C:
					f()
				}
			}
		}()
	}
	at := func(d time.Duration, f func()) {
		if d <= 0 {
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-done:
			case <-time.After(d):
				f()
			}
		}()
	}
	every(c.KillWorkerEvery, func() {
		ws := cl.names("asi-worker#")
		if len(ws) == 0 {
			return
		}
		n := ws[rng.Intn(len(ws))]
		cl.kill(n, "kill_worker")
		time.Sleep(time.Second)
		var i int
		_, _ = fmt.Sscanf(n, "asi-worker#%d", &i)
		cl.launch(n, 0, workerArgs(i)...)
	})
	at(c.KillLeaderAt, func() {
		for _, n := range cl.names("asi-scheduler#") {
			cl.mu.Lock()
			p := cl.procs[n]
			cl.mu.Unlock()
			if isLeader(p.port) {
				cl.kill(n, "kill_leader")
				time.Sleep(2 * time.Second)
				cl.launch(n, p.port, p.args...)
				return
			}
		}
		cl.record("kill_leader_skipped", "no leader found")
	})
	if c.Backend == "process" {
		every(c.KillSandboxEvery, func() {
			out, _ := exec.Command("pgrep", "-f", "sandboxd --listen tcp://127.0.0.1").Output()
			pids := strings.Fields(string(out))
			if len(pids) == 0 {
				return
			}
			pid := pids[rng.Intn(len(pids))]
			var p int
			_, _ = fmt.Sscan(pid, &p)
			_ = syscall.Kill(p, syscall.SIGKILL)
			cl.record("kill_sandbox", "pid "+pid)
		})
	}
	at(c.KillPoolMgrAt, func() {
		n := "asi-poolmgr#0"
		cl.kill(n, "kill_poolmgr")
		time.Sleep(time.Second)
		cl.launch(n, 0, poolArgs(0)...) // a fresh agent id: the old node is gone
	})

	werr := bench.Wait(ctx, s, runID, time.Now().Add(*timeout), log.Printf)
	close(done)
	wg.Wait()
	sum, err := bench.Summarize(ctx, s, runID)
	if err != nil {
		log.Fatal(err)
	}
	sum.Extra = map[string]float64{}
	for _, f := range cl.faults {
		sum.Extra["faults_"+f.Kind]++
	}
	var lost, requeued int
	_ = s.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state='LOST'), count(*) FILTER (WHERE state IN ('LOST','INFRA_FAILED')) FROM attempts`).Scan(&lost, &requeued)
	sum.Extra["attempts_lost"] = float64(lost)
	sum.Extra["attempts_failed_infra_or_lost"] = float64(requeued)

	// Stop everything, including sandboxd processes orphaned by the killed pool manager.
	for _, n := range cl.names("") {
		cl.mu.Lock()
		p := cl.procs[n]
		cl.mu.Unlock()
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
	}
	time.Sleep(2 * time.Second)
	_ = exec.Command("pkill", "-9", "-f", "sandboxd --listen tcp://127.0.0.1").Run()

	b, _ := json.MarshalIndent(sum, "", "  ")
	fmt.Println(string(b))
	if *runs != "" {
		dir, err := bench.WriteRunFolder(ctx, s, *runs, c.Name, c, sum)
		if err != nil {
			log.Fatal(err)
		}
		fb, _ := json.MarshalIndent(cl.faults, "", " ")
		_ = os.WriteFile(filepath.Join(dir, "raw", "faults.json"), fb, 0o644)
		fmt.Println("run folder:", dir)
	}
	if werr != nil || !sum.Pass {
		log.Printf("FAILED: wait=%v pass=%v", werr, sum.Pass)
		os.Exit(2)
	}
}
