package poolmgr

import (
	"math"
	"sort"
	"sync"
	"time"
)

// Sizing chooses a pool manager's warm target (docs/PLAN.md section 2.5):
//
//	target = claim rate per agent × p90 create time × 1.5
//
// bounded by Min and Max. The rate is measured from claims, but a pool
// that is too small also caps its own claim rate, so whenever tasks are
// waiting for a sandbox the target also grows by half per update. When the
// queue is empty the target decays toward the formula, at most a quarter
// per update, so a short lull does not throw the pool away.
type Sizing struct {
	Min, Max int
	// Headroom is the 1.5 in the formula.
	Headroom float64
	// OnDemand is the "cold" arm of the benchmark (docs/PLAN.md section 3.3):
	// no sandbox exists before a task waits for one. The target is this
	// agent's share of waiting tasks, with no headroom, bounded by Max.
	OnDemand bool
}

// Next returns the new target.
func (z Sizing) Next(current int, claimsPerSec float64, agents int, p90Create time.Duration, pending int) int {
	if agents < 1 {
		agents = 1
	}
	if z.OnDemand {
		want := (pending + agents - 1) / agents
		if z.Max > 0 && want > z.Max {
			want = z.Max
		}
		return want
	}
	h := z.Headroom
	if h <= 0 {
		h = 1.5
	}
	want := int(math.Ceil(claimsPerSec / float64(agents) * p90Create.Seconds() * h))
	if pending > 0 {
		grow := int(math.Ceil(float64(current) * 1.5))
		if grow < current+1 {
			grow = current + 1
		}
		if grow > want {
			want = grow
		}
	} else if want < current {
		floor := current - int(math.Ceil(float64(current)/4))
		if want < floor {
			want = floor
		}
	}
	if want < z.Min {
		want = z.Min
	}
	if z.Max > 0 && want > z.Max {
		want = z.Max
	}
	return want
}

// createStats keeps recent sandbox creation times.
type createStats struct {
	mu sync.Mutex
	xs []float64
}

func (c *createStats) add(d float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.xs = append(c.xs, d)
	if len(c.xs) > 200 {
		c.xs = c.xs[len(c.xs)-200:]
	}
}

// p90 returns the 90th percentile, or def with no samples yet.
func (c *createStats) p90(def time.Duration) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.xs) == 0 {
		return def
	}
	s := append([]float64(nil), c.xs...)
	sort.Float64s(s)
	return time.Duration(s[int(float64(len(s)-1)*0.9)] * float64(time.Second))
}
