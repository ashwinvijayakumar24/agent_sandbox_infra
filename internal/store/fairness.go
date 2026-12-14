package store

import (
	"context"
	"sort"
	"time"
)

// SetTenant creates or updates a tenant's weight and concurrency cap.
func (s *Store) SetTenant(ctx context.Context, id string, weight float64, maxConcurrent int) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO tenants (id, weight, max_concurrent) VALUES ($1,$2,$3)
		ON CONFLICT (id) DO UPDATE SET weight=EXCLUDED.weight, max_concurrent=EXCLUDED.max_concurrent`, id, weight, maxConcurrent)
	return err
}

// Interval is one attempt's hold on a worker slot and sandbox, from
// assignment to finish (or to "until" if still open).
type Interval struct {
	Tenant string
	Start  time.Time
	End    time.Time
}

// TenantIntervals returns every attempt that overlaps [from, until] for the
// given tenants. An attempt holds its slot from assignment, which is the
// moment the scheduler's quota and fair share count it as active.
func (s *Store) TenantIntervals(ctx context.Context, tenants []string, from, until time.Time) ([]Interval, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT t.tenant, a.assigned_at, coalesce(a.finished_at, $3)
		FROM attempts a JOIN tasks t ON t.id = a.task_id
		WHERE t.tenant = ANY($1) AND a.assigned_at <= $3 AND coalesce(a.finished_at, $3) >= $2`, tenants, from, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Interval
	for rows.Next() {
		var iv Interval
		if err := rows.Scan(&iv.Tenant, &iv.Start, &iv.End); err != nil {
			return nil, err
		}
		out = append(out, iv)
	}
	return out, rows.Err()
}

// MaxConcurrent returns the largest number of intervals of tenant open at
// one instant (an end at the same instant as a start is counted first).
func MaxConcurrent(ivs []Interval, tenant string) int {
	type ev struct {
		t time.Time
		d int
	}
	var evs []ev
	for _, iv := range ivs {
		if iv.Tenant == tenant {
			evs = append(evs, ev{iv.Start, 1}, ev{iv.End, -1})
		}
	}
	sort.Slice(evs, func(i, j int) bool {
		if evs[i].t.Equal(evs[j].t) {
			return evs[i].d < evs[j].d
		}
		return evs[i].t.Before(evs[j].t)
	})
	cur, peak := 0, 0
	for _, e := range evs {
		cur += e.d
		if cur > peak {
			peak = cur
		}
	}
	return peak
}

// SlotSeconds integrates each tenant's held slots over [from, to).
func SlotSeconds(ivs []Interval, from, to time.Time) map[string]float64 {
	out := map[string]float64{}
	for _, iv := range ivs {
		s, e := iv.Start, iv.End
		if s.Before(from) {
			s = from
		}
		if e.After(to) {
			e = to
		}
		if e.After(s) {
			out[iv.Tenant] += e.Sub(s).Seconds()
		}
	}
	return out
}

// QueueWaits returns, for every task of the run that was assigned, the time
// from queueing to its first assignment.
func (s *Store) QueueWaits(ctx context.Context, runIDs []string) ([]float64, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT extract(epoch FROM min(a.assigned_at) - t.created_at)
		FROM tasks t JOIN attempts a ON a.task_id = t.id
		WHERE t.run_id = ANY($1) GROUP BY t.id, t.created_at`, runIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []float64
	for rows.Next() {
		var w float64
		if err := rows.Scan(&w); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}
