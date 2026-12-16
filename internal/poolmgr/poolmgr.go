// Package poolmgr keeps a node's pool of warm sandboxes at its target size.
// It is the generic half of a node agent: the backend creates and destroys
// sandboxes; poolmgr publishes them to Postgres, destroys used ones, and
// reconciles both directions (docs/PLAN.md section 2.5).
package poolmgr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/backend"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/metrics"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

// Config sets the pool's shape.
type Config struct {
	AgentID     string
	Pool        string
	Node        string
	Target      int // warm + creating sandboxes to keep
	MaxCreating int // concurrent creations
	// MaxTotal caps every live sandbox of this pool manager (creating,
	// warm, claimed, resetting), 0 for no cap. Target counts only idle
	// sandboxes, so without a cap a caller that holds sandboxes without a
	// scheduler in front of it (RunOnce with many clients) makes the pool
	// create replacements without bound: one PACE node reached 60
	// sandboxes with target 8 on 2026-12-14.
	MaxTotal  int
	Interval  time.Duration // control loop period
	Reconcile time.Duration // reconciliation period
	// HeartbeatEvery is the agent heartbeat period (default 1 s). It runs
	// apart from the control loop, so slow backend calls cannot delay it.
	HeartbeatEvery time.Duration
	// Auto, when set, replaces the fixed Target with adaptive sizing;
	// Target is then the starting value.
	Auto *Sizing
}

// Manager runs the control loop.
type Manager struct {
	S   *store.Store
	B   backend.Backend
	Cfg Config
	Log *slog.Logger

	mu         sync.Mutex
	inProgress map[string]bool // ids being created or destroyed
	sem        chan struct{}
	ops        sync.WaitGroup // background creates and destroys
	target     atomic.Int64
	creates    createStats
}

// New returns a manager.
func New(s *store.Store, b backend.Backend, cfg Config, log *slog.Logger) *Manager {
	if cfg.MaxCreating <= 0 {
		cfg.MaxCreating = 4
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 200 * time.Millisecond
	}
	if cfg.Reconcile <= 0 {
		cfg.Reconcile = 5 * time.Second
	}
	if cfg.HeartbeatEvery <= 0 {
		cfg.HeartbeatEvery = time.Second
	}
	m := &Manager{S: s, B: b, Cfg: cfg, Log: log, inProgress: map[string]bool{}, sem: make(chan struct{}, cfg.MaxCreating)}
	m.target.Store(int64(cfg.Target))
	return m
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "sb-" + hex.EncodeToString(b)
}

// Run loops until ctx ends, then destroys this agent's sandboxes.
func (m *Manager) Run(ctx context.Context) error {
	if err := m.S.HeartbeatAgent(ctx, m.Cfg.AgentID, m.B.Name(), m.Cfg.Pool, m.Cfg.Node); err != nil {
		return err
	}
	// The heartbeat runs on its own goroutine. It used to share the control
	// loop, so a slow backend call there (one PACE node took 4.6 s per
	// Podman create, and listing was slow with it) delayed it past the
	// scheduler's 10 s limit. The agent was then declared dead and its
	// healthy sandboxes with it (scale session 17177738, 2026-12-15). The
	// heartbeat means "this process is alive", not "the loop is fast".
	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		m.heartbeatLoop(ctx)
	}()
	defer func() { <-hbDone }()
	m.collectOrphans(ctx)
	tick := time.NewTicker(m.Cfg.Interval)
	defer tick.Stop()
	lastRec, lastSize := time.Now(), time.Now()
	for {
		select {
		case <-ctx.Done():
			m.shutdown()
			return nil
		case <-tick.C:
		}
		if err := m.step(ctx); err != nil && ctx.Err() == nil {
			m.Log.Warn("pool step", "err", err)
		}
		every := 2 * time.Second
		if m.Cfg.Auto != nil && m.Cfg.Auto.OnDemand {
			every = 200 * time.Millisecond
		}
		if m.Cfg.Auto != nil && time.Since(lastSize) > every {
			m.resize(ctx)
			lastSize = time.Now()
		}
		if time.Since(lastRec) > m.Cfg.Reconcile {
			if err := m.reconcile(ctx); err != nil && ctx.Err() == nil {
				m.Log.Warn("reconcile", "err", err)
			}
			lastRec = time.Now()
		}
	}
}

// heartbeatLoop reports this agent alive every HeartbeatEvery until ctx ends.
func (m *Manager) heartbeatLoop(ctx context.Context) {
	t := time.NewTicker(m.Cfg.HeartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := m.S.HeartbeatAgent(ctx, m.Cfg.AgentID, m.B.Name(), m.Cfg.Pool, m.Cfg.Node); err != nil && ctx.Err() == nil {
			m.Log.Warn("agent heartbeat", "err", err)
		}
	}
}

func (m *Manager) busy(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.inProgress[id]
}

func (m *Manager) setBusy(id string, v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v {
		m.inProgress[id] = true
	} else {
		delete(m.inProgress, id)
	}
}

// step destroys drained sandboxes and creates new ones up to the target.
func (m *Manager) step(ctx context.Context) error {
	rows, err := m.S.AgentSandboxes(ctx, m.Cfg.AgentID)
	if err != nil {
		return err
	}
	counts := map[string]int{}
	reservedWarm := 0
	for _, r := range rows {
		counts[r.State]++
		if r.State == "warm" && r.Reserved {
			reservedWarm++
		}
		if r.State == "draining" && !m.busy(r.ID) {
			m.setBusy(r.ID, true)
			m.ops.Add(1)
			go m.destroy(r.ID, "drained")
		}
	}
	for _, st := range []string{"creating", "warm", "claimed", "resetting", "draining"} {
		metrics.PoolSandboxes.WithLabelValues(st).Set(float64(counts[st]))
	}
	// Sandboxes reserved for one run (in-run reuse) cannot serve other runs,
	// so they do not count toward the pool's free warm target. Sandboxes held
	// for a RunOnce reuse key do count (see store.SandboxRow.Reserved); a
	// caller that needs one evicts an idle reservation instead.
	target := int(m.target.Load())
	metrics.PoolTarget.Set(float64(target))
	deficit := target - (counts["warm"] - reservedWarm) - counts["creating"]
	if m.Cfg.MaxTotal > 0 {
		live := counts["creating"] + counts["warm"] + counts["claimed"] + counts["resetting"]
		if room := m.Cfg.MaxTotal - live; deficit > room {
			deficit = room
		}
	}
	for i := 0; i < deficit; i++ {
		select {
		case m.sem <- struct{}{}:
		default:
			return nil // MaxCreating in flight
		}
		id := newID()
		if err := m.S.InsertSandbox(ctx, id, m.Cfg.AgentID, m.B.Name(), m.Cfg.Pool, m.Cfg.Node); err != nil {
			<-m.sem
			return err
		}
		m.setBusy(id, true)
		m.ops.Add(1)
		go m.create(id)
	}
	return nil
}

func (m *Manager) create(id string) {
	defer m.ops.Done()
	defer func() { <-m.sem; m.setBusy(id, false) }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	start := time.Now()
	ep, err := m.B.Create(ctx, id)
	el := time.Since(start).Seconds()
	if err != nil {
		metrics.SandboxCreateErrors.WithLabelValues(m.B.Name()).Inc()
		m.Log.Warn("create sandbox", "id", id, "err", err)
		_ = m.S.MarkDead(context.Background(), id, "create failed")
		return
	}
	metrics.SandboxCreateSeconds.WithLabelValues(m.B.Name()).Observe(el)
	m.creates.add(el)
	if err := m.S.MarkWarm(context.Background(), id, ep, el); err != nil {
		m.Log.Warn("publish sandbox", "id", id, "err", err)
		_ = m.B.Destroy(context.Background(), id)
		_ = m.S.MarkDead(context.Background(), id, "publish failed")
	}
}

func (m *Manager) destroy(id, why string) {
	defer m.ops.Done()
	defer m.setBusy(id, false)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := m.B.Destroy(ctx, id); err != nil {
		m.Log.Warn("destroy sandbox", "id", id, "err", err)
	}
	metrics.SandboxDestroyed.WithLabelValues(m.B.Name()).Inc()
	if err := m.S.MarkDead(ctx, id, why); err != nil {
		m.Log.Warn("mark dead", "id", id, "err", err)
	}
}

// reconcile compares rows with what actually exists: a row whose sandbox is
// gone is marked dead (failing any attempt using it); a sandbox with no live
// row is destroyed.
//
// Order matters. Rows are read before the backend is listed, so a sandbox
// created between the two reads cannot look vanished; and rows are read
// again after listing, so the same sandbox cannot look orphaned.
func (m *Manager) reconcile(ctx context.Context) error {
	before, err := m.S.AgentSandboxes(ctx, m.Cfg.AgentID)
	if err != nil {
		return err
	}
	live, err := m.B.List(ctx)
	if err != nil {
		return err
	}
	exists := map[string]bool{}
	for _, id := range live {
		exists[id] = true
	}
	for _, r := range before {
		if (r.State == "warm" || r.State == "claimed" || r.State == "resetting") && !exists[r.ID] && !m.busy(r.ID) {
			metrics.SandboxVanished.WithLabelValues(m.B.Name()).Inc()
			m.Log.Warn("sandbox vanished", "id", r.ID, "state", r.State)
			if err := m.S.MarkDead(ctx, r.ID, "sandbox vanished"); err != nil {
				return err
			}
		}
	}
	after, err := m.S.AgentSandboxes(ctx, m.Cfg.AgentID)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, r := range after {
		known[r.ID] = true
	}
	for _, id := range live {
		if !known[id] && !m.busy(id) {
			m.setBusy(id, true)
			m.ops.Add(1)
			go m.destroy(id, "orphan")
		}
	}
	return nil
}

// resize applies adaptive sizing from the pool's recent demand.
func (m *Manager) resize(ctx context.Context) {
	d, err := m.S.PoolDemand(ctx, m.Cfg.Pool, 30*time.Second)
	if err != nil {
		if ctx.Err() == nil {
			m.Log.Warn("pool demand", "err", err)
		}
		return
	}
	cur := int(m.target.Load())
	next := m.Cfg.Auto.Next(cur, d.ClaimsPerSec, d.Agents, m.creates.p90(2*time.Second), d.Pending)
	if next != cur {
		m.Log.Info("resize pool", "from", cur, "to", next, "claims_per_s", d.ClaimsPerSec, "agents", d.Agents, "pending", d.Pending)
		m.target.Store(int64(next))
	}
}

// shutdown waits for in-flight creates and destroys, so that no sandbox
// finishes starting after the final listing, then destroys everything.
func (m *Manager) shutdown() {
	m.ops.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ids, _ := m.B.List(ctx)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_ = m.B.Destroy(ctx, id)
			_ = m.S.MarkDead(ctx, id, "agent shutdown")
		}(id)
	}
	wg.Wait()
}

// foreignLister is implemented by backends that can see sandboxes made by
// other pool managers on the same machine (the container backend).
type foreignLister interface {
	Foreign(ctx context.Context) (map[string]string, error)
	RemoveName(ctx context.Context, name string) error
}

// collectOrphans removes sandboxes left on this machine by pool managers
// that are dead: for example containers whose creation was in flight when
// a pool manager was killed (found in the PACE fault session). Sandboxes
// of live pool managers are left alone.
func (m *Manager) collectOrphans(ctx context.Context) {
	fl, ok := m.B.(foreignLister)
	if !ok {
		return
	}
	foreign, err := fl.Foreign(ctx)
	if err != nil {
		m.Log.Warn("list foreign sandboxes", "err", err)
		return
	}
	alive := map[string]bool{}
	for name, agent := range foreign {
		a, seen := alive[agent]
		if !seen {
			if a, err = m.S.AgentAlive(ctx, agent, 30*time.Second); err != nil {
				return
			}
			alive[agent] = a
		}
		if !a {
			if err := fl.RemoveName(ctx, name); err == nil {
				m.Log.Info("removed orphan sandbox", "name", name, "dead_agent", agent)
			}
		}
	}
}
