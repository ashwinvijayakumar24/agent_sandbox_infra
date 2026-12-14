// Package metrics declares every Prometheus metric in one place, so names
// and label sets stay consistent across components. Labels never include
// task or run ids: one label value per task would grow without bound.
package metrics

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	// Scheduler.
	SchedTicks           = prometheus.NewCounter(prometheus.CounterOpts{Name: "asi_sched_ticks_total", Help: "Scheduling ticks run while leader."})
	SchedTickSeconds     = prometheus.NewHistogram(prometheus.HistogramOpts{Name: "asi_sched_tick_seconds", Help: "Duration of one scheduling tick.", Buckets: prometheus.ExponentialBuckets(0.001, 2, 14)})
	SchedDecisions       = prometheus.NewCounter(prometheus.CounterOpts{Name: "asi_sched_assignments_total", Help: "Tasks assigned to a worker and sandbox."})
	RunOnceTotal         = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "asi_runonce_total", Help: "SandboxService.RunOnce calls by outcome (fresh, reused, retried, failed)."}, []string{"outcome"})
	RunOnceSeconds       = prometheus.NewHistogram(prometheus.HistogramOpts{Name: "asi_runonce_seconds", Help: "RunOnce end to end, including the claim wait.", Buckets: prometheus.ExponentialBuckets(0.002, 2, 16)})
	SessionClaimSeconds  = prometheus.NewHistogram(prometheus.HistogramOpts{Name: "asi_session_claim_seconds", Help: "Waiting for a warm sandbox for a session or RunOnce.", Buckets: prometheus.ExponentialBuckets(0.0005, 2, 18)})
	SessionClaimTimeouts = prometheus.NewCounter(prometheus.CounterOpts{Name: "asi_session_claim_timeouts_total", Help: "Claims that found no warm sandbox within their timeout."})
	TenantActive         = prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "asi_tenant_active", Help: "A tenant's assigned and running attempts, read by the scheduler each tick."}, []string{"tenant"})
	TenantCap            = prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "asi_tenant_cap", Help: "A tenant's concurrency quota (absent when unlimited)."}, []string{"tenant"})
	ReuseEvictions       = prometheus.NewCounter(prometheus.CounterOpts{Name: "asi_reuse_evictions_total", Help: "Idle reuse-key reservations drained so a waiting caller can get a fresh sandbox."})
	PoolTarget           = prometheus.NewGauge(prometheus.GaugeOpts{Name: "asi_pool_target", Help: "This pool manager's current warm target (fixed or adaptive)."})
	SandboxResets        = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "asi_sandbox_resets_total", Help: "In-run reuse resets by outcome (full, partial, failed)."}, []string{"outcome"})
	SandboxResetSeconds  = prometheus.NewHistogram(prometheus.HistogramOpts{Name: "asi_sandbox_reset_seconds", Help: "sandboxd Reset round trip.", Buckets: prometheus.ExponentialBuckets(0.001, 2, 14)})
	SchedAssignSeconds   = prometheus.NewHistogram(prometheus.HistogramOpts{Name: "asi_sched_claim_seconds", Help: "One Assign transaction: claim warm sandboxes and open attempts.", Buckets: prometheus.ExponentialBuckets(0.0005, 2, 14)})
	SchedNoSandbox       = prometheus.NewCounter(prometheus.CounterOpts{Name: "asi_sched_no_warm_sandbox_total", Help: "Decisions dropped because the pool had no warm sandbox."})
	SchedIsLeader        = prometheus.NewGauge(prometheus.GaugeOpts{Name: "asi_sched_is_leader", Help: "1 while this scheduler holds the leader lock."})
	SchedLeaderChanges   = prometheus.NewCounter(prometheus.CounterOpts{Name: "asi_sched_leadership_acquired_total", Help: "Times this scheduler became leader."})
	ReapExpired          = prometheus.NewCounter(prometheus.CounterOpts{Name: "asi_lease_expiries_total", Help: "Attempts whose lease expired."})
	ReapRequeued         = prometheus.NewCounter(prometheus.CounterOpts{Name: "asi_tasks_requeued_total", Help: "Tasks requeued after an infrastructure failure."})
	ReapErrored          = prometheus.NewCounter(prometheus.CounterOpts{Name: "asi_tasks_errored_total", Help: "Tasks that ran out of infrastructure retries."})
	ReapTimedOut         = prometheus.NewCounter(prometheus.CounterOpts{Name: "asi_tasks_timed_out_total", Help: "Tasks over their run's task timeout."})
	TasksByState         = prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "asi_tasks", Help: "Tasks by state (sampled by the scheduler)."}, []string{"state"})
	WarmSandboxes        = prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "asi_warm_sandboxes", Help: "Warm sandboxes by pool (sampled by the scheduler)."}, []string{"pool"})

	// Worker.
	WorkerAttempts     = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "asi_worker_attempts_total", Help: "Attempts finished by a worker, by outcome."}, []string{"outcome"})
	WorkerInflight     = prometheus.NewGauge(prometheus.GaugeOpts{Name: "asi_worker_inflight", Help: "Attempts running on this worker."})
	ClaimToStart       = prometheus.NewHistogram(prometheus.HistogramOpts{Name: "asi_assign_to_start_seconds", Help: "Assignment to the worker starting the attempt.", Buckets: prometheus.ExponentialBuckets(0.001, 2, 14)})
	SandboxCallSeconds = prometheus.NewHistogram(prometheus.HistogramOpts{Name: "asi_sandbox_call_seconds", Help: "One sandbox Run call as seen by the worker.", Buckets: prometheus.ExponentialBuckets(0.001, 2, 16)})
	RejectedCommits    = prometheus.NewCounter(prometheus.CounterOpts{Name: "asi_rejected_commits_total", Help: "Commits rejected by the fencing check."})
	LostLeases         = prometheus.NewCounter(prometheus.CounterOpts{Name: "asi_worker_lost_leases_total", Help: "Attempts a worker abandoned because its heartbeat was fenced."})

	// Pool manager / node agent.
	SandboxCreateSeconds = prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "asi_sandbox_create_seconds", Help: "Sandbox creation until sandboxd is healthy.", Buckets: prometheus.ExponentialBuckets(0.01, 2, 14)}, []string{"backend"})
	SandboxCreateErrors  = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "asi_sandbox_create_errors_total", Help: "Failed sandbox creations."}, []string{"backend"})
	SandboxDestroyed     = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "asi_sandboxes_destroyed_total", Help: "Sandboxes destroyed."}, []string{"backend"})
	SandboxVanished      = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "asi_sandboxes_vanished_total", Help: "Sandboxes found dead by reconciliation."}, []string{"backend"})
	PoolSandboxes        = prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "asi_pool_sandboxes", Help: "This agent's sandboxes by state."}, []string{"state"})
)

func init() {
	prometheus.MustRegister(RunOnceTotal, RunOnceSeconds, SessionClaimSeconds, SessionClaimTimeouts, ReuseEvictions, TenantActive, TenantCap, PoolTarget, SandboxResets, SandboxResetSeconds, SchedTicks, SchedTickSeconds, SchedAssignSeconds, SchedDecisions, SchedNoSandbox, SchedIsLeader, SchedLeaderChanges,
		ReapExpired, ReapRequeued, ReapErrored, ReapTimedOut, TasksByState, WarmSandboxes,
		WorkerAttempts, WorkerInflight, ClaimToStart, SandboxCallSeconds, RejectedCommits, LostLeases,
		SandboxCreateSeconds, SandboxCreateErrors, SandboxDestroyed, SandboxVanished, PoolSandboxes)
}

// Serve exposes /metrics on addr in the background ("" disables it).
func Serve(addr string) {
	if addr == "" {
		return
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	go func() { _ = http.ListenAndServe(addr, mux) }() //nolint:gosec // metrics endpoint, no request bodies
}
