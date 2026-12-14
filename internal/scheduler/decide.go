// Package scheduler is the leader-elected brain of the control plane: each
// tick it reaps lost leases, then assigns pending tasks to workers and warm
// sandboxes under fair sharing and quotas.
package scheduler

import (
	"sort"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

// Decide picks assignments for one tick. It is a pure function of the
// scheduling state so it can be tested without a database.
//
// Policy: repeatedly give the next slot to the tenant with the lowest
// weighted usage, (active + assigned this tick) / weight, among tenants
// that still have eligible candidates and are under their cap. Within a
// tenant, candidates arrive ordered by priority then queue time. A
// candidate is skipped if its run is at its concurrency cap or its pool has
// no warm sandbox left this tick. Each decision goes to the worker with the
// most free slots.
func Decide(st store.SchedState, maxDecisions int) []store.Decision {
	byTenant := map[string][]store.Candidate{}
	var tenants []string
	for _, c := range st.Candidates {
		if _, ok := byTenant[c.Tenant]; !ok {
			tenants = append(tenants, c.Tenant)
		}
		byTenant[c.Tenant] = append(byTenant[c.Tenant], c)
	}
	sort.Strings(tenants) // deterministic tie-breaks

	type wslot struct {
		id   string
		free int
	}
	var workers []wslot
	total := 0
	for id, f := range st.WorkerFree {
		workers = append(workers, wslot{id, f})
		total += f
	}
	sort.Slice(workers, func(i, j int) bool { return workers[i].id < workers[j].id })
	if maxDecisions > 0 && total > maxDecisions {
		total = maxDecisions
	}

	warm := map[string]int{}
	for p, n := range st.WarmByPool {
		warm[p] = n
	}
	active := map[string]float64{}
	for t, n := range st.TenantActive {
		active[t] = float64(n)
	}
	runActive := map[string]int{}
	for r, n := range st.RunActive {
		runActive[r] = n
	}
	pos := map[string]int{}

	var out []store.Decision
	for len(out) < total {
		best := ""
		bestUse := 0.0
		for _, t := range tenants {
			// Advance past candidates that cannot run this tick.
			for pos[t] < len(byTenant[t]) {
				c := byTenant[t][pos[t]]
				if cp := st.RunCap[c.RunID]; cp > 0 && runActive[c.RunID] >= cp {
					pos[t]++
					continue
				}
				if warm[c.Pool] <= 0 {
					pos[t]++
					continue
				}
				break
			}
			if pos[t] >= len(byTenant[t]) {
				continue
			}
			if cp := st.TenantCap[t]; cp > 0 && int(active[t]) >= cp {
				continue
			}
			w := st.TenantWeight[t]
			if w <= 0 {
				w = 1
			}
			use := active[t] / w
			if best == "" || use < bestUse {
				best, bestUse = t, use
			}
		}
		if best == "" {
			break
		}
		c := byTenant[best][pos[best]]
		pos[best]++
		// Worker with the most free slots.
		wi := -1
		for i := range workers {
			if workers[i].free > 0 && (wi < 0 || workers[i].free > workers[wi].free) {
				wi = i
			}
		}
		if wi < 0 {
			break
		}
		workers[wi].free--
		warm[c.Pool]--
		active[best]++
		runActive[c.RunID]++
		out = append(out, store.Decision{TaskID: c.TaskID, RunID: c.RunID, WorkerID: workers[wi].id, Pool: c.Pool})
	}
	return out
}
