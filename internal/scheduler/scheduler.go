package scheduler

import (
	"context"
	"log/slog"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/metrics"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

// Config tunes the loop.
type Config struct {
	DSN          string
	Tick         time.Duration // scheduling period while leader
	Standby      time.Duration // how often a standby retries the lock
	PerTenant    int           // candidates loaded per tenant per tick
	MaxDecisions int           // per tick (0 = bounded by free worker slots)
	WorkerStale  time.Duration
	AgentStale   time.Duration
	ReapLimit    int
	// ReserveWarm keeps this many warm sandboxes in every pool for
	// interactive and RL work (see Decide).
	ReserveWarm int
}

// Scheduler runs the leader loop.
type Scheduler struct {
	S   *store.Store
	Cfg Config
	Log *slog.Logger
}

// Run blocks until ctx ends. It competes for leadership, and while leader it
// reaps and schedules every Tick.
func (s *Scheduler) Run(ctx context.Context) error {
	c := s.Cfg
	if c.Tick <= 0 {
		c.Tick = 50 * time.Millisecond
	}
	if c.Standby <= 0 {
		c.Standby = time.Second
	}
	if c.PerTenant <= 0 {
		c.PerTenant = 2000
	}
	if c.WorkerStale <= 0 {
		c.WorkerStale = 10 * time.Second
	}
	if c.AgentStale <= 0 {
		c.AgentStale = 10 * time.Second
	}
	if c.ReapLimit <= 0 {
		c.ReapLimit = 500
	}
	for ctx.Err() == nil {
		l, err := store.TryLead(ctx, c.DSN)
		if err != nil {
			s.Log.Warn("leader election", "err", err)
		}
		if l == nil {
			metrics.SchedIsLeader.Set(0)
			sleep(ctx, c.Standby)
			continue
		}
		metrics.SchedIsLeader.Set(1)
		metrics.SchedLeaderChanges.Inc()
		s.Log.Info("became leader")
		s.lead(ctx, l, c)
		metrics.SchedIsLeader.Set(0)
		l.Release(context.Background())
		s.Log.Info("lost leadership")
	}
	return nil
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func (s *Scheduler) lead(ctx context.Context, l *store.Leader, c Config) {
	t := time.NewTicker(c.Tick)
	defer t.Stop()
	lastCheck, lastGauges := time.Now(), time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if time.Since(lastCheck) > time.Second {
			if err := l.Check(ctx); err != nil {
				s.Log.Warn("leader session lost", "err", err)
				return
			}
			lastCheck = time.Now()
		}
		start := time.Now()
		rs, err := s.S.Reap(ctx, c.AgentStale, c.ReapLimit)
		if err != nil {
			s.Log.Warn("reap", "err", err)
		}
		metrics.ReapExpired.Add(float64(rs.LeasesExpired))
		metrics.ReapRequeued.Add(float64(rs.Requeued))
		metrics.ReapErrored.Add(float64(rs.Errored))
		metrics.ReapTimedOut.Add(float64(rs.TimedOut))
		if rs.LeasesExpired+rs.TimedOut+rs.DeadSandboxes > 0 {
			s.Log.Info("reaped", "expired", rs.LeasesExpired, "requeued", rs.Requeued, "errored", rs.Errored,
				"timed_out", rs.TimedOut, "dead_agents", rs.DeadAgents, "dead_sandboxes", rs.DeadSandboxes)
		}
		st, err := s.S.LoadSchedState(ctx, c.PerTenant, c.WorkerStale)
		if err != nil {
			s.Log.Warn("load state", "err", err)
			continue
		}
		// Per-tenant usage and quota, so "no tenant exceeds its concurrency
		// quota" can be checked from metrics. Active counts assigned and
		// running attempts, as seen at the start of this tick.
		for t, n := range st.TenantActive {
			metrics.TenantActive.WithLabelValues(t).Set(float64(n))
		}
		for t, n := range st.TenantCap {
			metrics.TenantCap.WithLabelValues(t).Set(float64(n))
		}
		if c.ReserveWarm > 0 {
			st.ReserveWarm = map[string]int{}
			for p := range st.WarmByPool {
				st.ReserveWarm[p] = c.ReserveWarm
			}
		}
		ds := Decide(st, c.MaxDecisions)
		if len(ds) > 0 {
			t0 := time.Now()
			as, err := s.S.Assign(ctx, ds)
			metrics.SchedAssignSeconds.Observe(time.Since(t0).Seconds())
			if err != nil {
				s.Log.Warn("assign", "err", err)
			}
			metrics.SchedDecisions.Add(float64(len(as)))
			metrics.SchedNoSandbox.Add(float64(len(ds) - len(as)))
		}
		metrics.SchedTicks.Inc()
		metrics.SchedTickSeconds.Observe(time.Since(start).Seconds())
		if time.Since(lastGauges) > 2*time.Second {
			for p, n := range st.WarmByPool {
				metrics.WarmSandboxes.WithLabelValues(p).Set(float64(n))
			}
			if counts, err := s.S.TaskCounts(ctx); err == nil {
				for _, st := range []string{store.Pending, store.Assigned, store.Running, store.Succeeded, store.Failed, store.Errored, store.TimedOut, store.Cancelled} {
					metrics.TasksByState.WithLabelValues(st).Set(float64(counts[st]))
				}
			}
			lastGauges = time.Now()
		}
	}
}
