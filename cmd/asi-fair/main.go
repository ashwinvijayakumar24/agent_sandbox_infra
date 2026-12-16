// Command asi-fair runs the M7 fairness benchmark (docs/PLAN.md M7) against a
// running control plane, then measures from the attempts table:
//
//   - shares: two batch tenants with weights 2:1 both saturate the cluster;
//     their held slot-seconds should come within 5% of 2:1;
//   - quota: a third batch tenant has a concurrency cap; its peak number of
//     held slots must never exceed it;
//   - priority: an RL-priority tenant submits small bursts throughout; the
//     p99 time from queueing to assignment should stay under 5 s.
//
// Batch runs are cancelled when the measurement ends; tasks still running
// then finish normally.
//
//	asi-fair --traces traces/synth.jsonl --duration 10m --runs benchmarks/runs
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/bench"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/benchrec"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/cli"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/scheduler"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/stats"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

type config struct {
	Name         string  `json:"name"`
	Traces       string  `json:"traces"`
	Pool         string  `json:"pool"`
	DurationS    float64 `json:"duration_s"`
	WarmupS      float64 `json:"warmup_s"`
	WindowS      float64 `json:"window_s"`
	BatchTasks   int     `json:"batch_tasks_per_tenant"`
	WeightA      float64 `json:"weight_a"`
	WeightB      float64 `json:"weight_b"`
	CappedCap    int     `json:"capped_tenant_cap"`
	RLBurst      int     `json:"rl_burst"`
	RLIntervalS  float64 `json:"rl_interval_s"`
	LatencyScale float64 `json:"latency_scale"`
	Python       string  `json:"python"`
	ReuseMax     int     `json:"reuse_max"`
	Note         string  `json:"note"`
}

type window struct {
	StartS float64            `json:"start_s"`
	Slots  map[string]float64 `json:"slot_seconds"`
	RatioA float64            `json:"ratio_a_to_b"`
}

type summary struct {
	MeasuredS      float64            `json:"measured_s"`
	SlotSeconds    map[string]float64 `json:"slot_seconds"`
	RatioAB        float64            `json:"ratio_a_to_b"`
	TargetRatio    float64            `json:"target_ratio"`
	RatioErr       float64            `json:"ratio_relative_error"`
	WindowsWithin5 float64            `json:"fraction_of_windows_within_5pct"`
	CappedPeak     int                `json:"capped_tenant_peak"`
	CappedCap      int                `json:"capped_tenant_cap"`
	// MetricsPeak is the highest asi_tenant_active value scraped from the
	// schedulers' /metrics (once a second) per tenant: the quota check from
	// metrics. CappedPeak, from attempt intervals, is exact; the scrape can
	// miss a spike shorter than a second.
	MetricsPeak     map[string]float64 `json:"tenant_active_peak_from_metrics,omitempty"`
	RLTasks         int                `json:"rl_tasks_assigned"`
	RLWaitP50       float64            `json:"rl_queue_wait_p50_s"`
	RLWaitP99       float64            `json:"rl_queue_wait_p99_s"`
	RLWaitMax       float64            `json:"rl_queue_wait_max_s"`
	BatchWaitP50    float64            `json:"batch_a_queue_wait_p50_s"`
	SharesPass      bool               `json:"shares_pass"`
	QuotaPass       bool               `json:"quota_pass"`
	PriorityPass    bool               `json:"priority_pass"`
	RunIDs          map[string]string  `json:"batch_run_ids"`
	RLRuns          int                `json:"rl_runs"`
	SaturationCheck map[string]int     `json:"pending_at_end"`
}

const (
	tA, tB, tC, tRL = "fair-a", "fair-b", "fair-capped", "fair-rl"
)

func main() {
	var c config
	dsn := flag.String("dsn", cli.Env("ASI_DSN", ""), "Postgres DSN")
	flag.StringVar(&c.Name, "name", "m7_fairness", "run name")
	flag.StringVar(&c.Traces, "traces", "", "trace file or directory")
	flag.StringVar(&c.Pool, "pool", "default", "sandbox pool")
	dur := flag.Duration("duration", 10*time.Minute, "measurement length (after warm-up)")
	warm := flag.Duration("warmup", 30*time.Second, "excluded start-up period")
	win := flag.Duration("window", 30*time.Second, "share window")
	flag.IntVar(&c.BatchTasks, "batch-tasks", 50000, "tasks per batch tenant (enough to stay saturated)")
	flag.Float64Var(&c.WeightA, "weight-a", 2, "weight of tenant A")
	flag.Float64Var(&c.WeightB, "weight-b", 1, "weight of tenant B")
	flag.IntVar(&c.CappedCap, "cap", 4, "concurrency cap of the capped tenant")
	flag.IntVar(&c.RLBurst, "rl-burst", 8, "tasks per RL-priority burst")
	rlEvery := flag.Duration("rl-interval", 5*time.Second, "time between RL bursts")
	flag.Float64Var(&c.LatencyScale, "latency-scale", 0.3, "model latency multiplier")
	flag.StringVar(&c.Python, "python", "python3", "interpreter replacing recorded python paths")
	flag.IntVar(&c.ReuseMax, "reuse-max", 0, "in-run reuse for every run")
	flag.StringVar(&c.Note, "note", "", "free-text note")
	runs := flag.String("runs", "benchmarks/runs", "where run folders go ('' = do not record)")
	scrape := flag.String("scrape", "", "comma-separated scheduler /metrics URLs to sample asi_tenant_active from")
	flag.Parse()
	c.DurationS, c.WarmupS, c.WindowS, c.RLIntervalS = dur.Seconds(), warm.Seconds(), win.Seconds(), rlEvery.Seconds()

	ctx, stop := cli.SignalContext()
	defer stop()
	s, err := store.Open(ctx, *dsn, 8)
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	eps, err := bench.LoadTraces(c.Traces)
	if err != nil {
		log.Fatal(err)
	}
	for _, t := range []struct {
		id  string
		w   float64
		cap int
	}{{tA, c.WeightA, 0}, {tB, c.WeightB, 0}, {tC, 1, c.CappedCap}, {tRL, 1, 0}} {
		if err := s.SetTenant(ctx, t.id, t.w, t.cap); err != nil {
			log.Fatal(err)
		}
	}
	submit := func(name, tenant string, prio, n int) string {
		id, err := bench.Submit(ctx, s, name, tenant, c.Pool, prio, eps, n, c.LatencyScale, c.Python, 10, 5, 0, c.ReuseMax, 0, nil)
		if err != nil {
			log.Fatal(err)
		}
		return id
	}
	batch := map[string]string{
		tA: submit(c.Name+"-a", tA, scheduler.PriorityBatch, c.BatchTasks),
		tB: submit(c.Name+"-b", tB, scheduler.PriorityBatch, c.BatchTasks),
		tC: submit(c.Name+"-capped", tC, scheduler.PriorityBatch, c.BatchTasks),
	}
	peak := map[string]float64{}
	var peakMu sync.Mutex
	scrapeCtx, stopScrape := context.WithCancel(ctx)
	if *scrape != "" {
		go scrapePeaks(scrapeCtx, strings.Split(*scrape, ","), peak, &peakMu)
	}
	t0 := time.Now()
	from := t0.Add(*warm)
	until := from.Add(*dur)
	var rlRuns []string
	tick := time.NewTicker(*rlEvery)
	for time.Now().Before(until) {
		select {
		case <-ctx.Done():
			log.Fatal("interrupted")
		case <-tick.C:
			if time.Now().After(from.Add(-*rlEvery)) {
				rlRuns = append(rlRuns, submit(fmt.Sprintf("%s-rl%03d", c.Name, len(rlRuns)), tRL, scheduler.PriorityRL, c.RLBurst))
			}
			if len(rlRuns)%12 == 0 {
				st, _ := s.TaskCounts(ctx)
				log.Printf("t=%.0fs tasks=%v", time.Since(t0).Seconds(), st)
			}
		}
	}
	tick.Stop()
	stopScrape()
	pending := map[string]int{}
	for ten, id := range batch {
		st, _ := s.GetRun(ctx, id)
		pending[ten] = st.ByState["PENDING"]
	}
	for _, id := range batch {
		_ = s.CancelRun(ctx, id)
	}
	// Let the last RL bursts be assigned before reading waits.
	time.Sleep(10 * time.Second)

	ivs, err := s.TenantIntervals(ctx, []string{tA, tB, tC, tRL}, from, until)
	if err != nil {
		log.Fatal(err)
	}
	sum := summary{MeasuredS: until.Sub(from).Seconds(), CappedCap: c.CappedCap, TargetRatio: c.WeightA / c.WeightB,
		RunIDs: batch, RLRuns: len(rlRuns), SaturationCheck: pending}
	sum.SlotSeconds = store.SlotSeconds(ivs, from, until)
	sum.RatioAB = sum.SlotSeconds[tA] / sum.SlotSeconds[tB]
	sum.RatioErr = math.Abs(sum.RatioAB/sum.TargetRatio - 1)
	var windows []window
	ok := 0
	for w := from; w.Before(until); w = w.Add(*win) {
		ss := store.SlotSeconds(ivs, w, w.Add(*win))
		r := ss[tA] / ss[tB]
		windows = append(windows, window{StartS: w.Sub(from).Seconds(), Slots: ss, RatioA: r})
		if math.Abs(r/sum.TargetRatio-1) <= 0.05 {
			ok++
		}
	}
	sum.WindowsWithin5 = float64(ok) / float64(len(windows))
	sum.CappedPeak = store.MaxConcurrent(ivs, tC)
	waits, err := s.QueueWaits(ctx, rlRuns)
	if err != nil {
		log.Fatal(err)
	}
	sum.RLTasks = len(waits)
	sum.RLWaitP50, sum.RLWaitP99 = stats.Percentile(waits, 50), stats.Percentile(waits, 99)
	for _, w := range waits {
		sum.RLWaitMax = math.Max(sum.RLWaitMax, w)
	}
	if bw, err := s.QueueWaits(ctx, []string{batch[tA]}); err == nil {
		sum.BatchWaitP50 = stats.Percentile(bw, 50)
	}
	sum.SharesPass = sum.RatioErr <= 0.05 && pending[tA] > 0 && pending[tB] > 0
	sum.QuotaPass = sum.CappedPeak <= c.CappedCap
	if *scrape != "" {
		peakMu.Lock()
		sum.MetricsPeak = peak
		peakMu.Unlock()
		sum.QuotaPass = sum.QuotaPass && peak[tC] <= float64(c.CappedCap)
	}
	sum.PriorityPass = sum.RLTasks > 0 && sum.RLWaitP99 < 5
	fmt.Printf("%+v\n", sum)
	if *runs != "" {
		r, _, err := benchrec.New(*runs, c.Name, c)
		if err != nil {
			log.Fatal(err)
		}
		_ = r.WriteJSON("summary.json", sum)
		_ = r.WriteJSON("raw/windows.json", windows)
		fmt.Println("run folder:", r.Dir)
	}
	if !sum.SharesPass || !sum.QuotaPass || !sum.PriorityPass {
		os.Exit(1)
	}
}

// scrapePeaks samples asi_tenant_active from each URL once a second and
// keeps the highest value seen per tenant.
func scrapePeaks(ctx context.Context, urls []string, peak map[string]float64, mu *sync.Mutex) {
	cl := &http.Client{Timeout: 2 * time.Second}
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		for _, u := range urls {
			resp, err := cl.Get(u)
			if err != nil {
				continue
			}
			sc := bufio.NewScanner(resp.Body)
			for sc.Scan() {
				line := sc.Text()
				if !strings.HasPrefix(line, `asi_tenant_active{tenant="`) {
					continue
				}
				rest := strings.TrimPrefix(line, `asi_tenant_active{tenant="`)
				i := strings.Index(rest, `"} `)
				if i < 0 {
					continue
				}
				v, err := strconv.ParseFloat(strings.TrimSpace(rest[i+3:]), 64)
				if err != nil {
					continue
				}
				mu.Lock()
				if v > peak[rest[:i]] {
					peak[rest[:i]] = v
				}
				mu.Unlock()
			}
			_ = resp.Body.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
