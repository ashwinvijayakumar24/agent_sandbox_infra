package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// TaskTiming is one task's timeline, for benchmark reports.
type TaskTiming struct {
	TaskID        string
	State         string
	Created       time.Time
	FirstAssigned *time.Time
	LastStarted   *time.Time
	ResultAt      *time.Time
	Attempts      int
	InfraFailures int
	Output        []byte
	Timings       []byte
	SandboxCreate *float64
}

// RunTimings returns every task's timeline for a run.
func (s *Store) RunTimings(ctx context.Context, runID string) ([]TaskTiming, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT t.id, t.state, t.created_at,
		       (SELECT min(assigned_at) FROM attempts a WHERE a.task_id=t.id),
		       (SELECT max(started_at) FROM attempts a WHERE a.task_id=t.id),
		       r.created_at, t.current_attempt, t.infra_failures, r.output,
		       (SELECT timings FROM attempts a WHERE a.task_id=t.id AND a.attempt=r.attempt),
		       (SELECT s.create_s FROM attempts a JOIN sandboxes s ON s.id=a.sandbox_id WHERE a.task_id=t.id AND a.attempt=r.attempt)
		FROM tasks t LEFT JOIN results r ON r.task_id=t.id
		WHERE t.run_id=$1 ORDER BY t.idx`, runID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TaskTiming, error) {
		var x TaskTiming
		err := r.Scan(&x.TaskID, &x.State, &x.Created, &x.FirstAssigned, &x.LastStarted, &x.ResultAt,
			&x.Attempts, &x.InfraFailures, &x.Output, &x.Timings, &x.SandboxCreate)
		return x, err
	})
}

// TaskCounts returns task counts by state across all runs.
func (s *Store) TaskCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.Pool.Query(ctx, `SELECT state, count(*) FROM tasks GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]int{}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, err
		}
		m[st] = n
	}
	return m, rows.Err()
}

// PoolDemand is a pool's recent demand, for adaptive sizing.
type PoolDemand struct {
	ClaimsPerSec float64
	Pending      int
	Agents       int
}

// PoolDemand measures claims over the last window, pending tasks waiting
// for the pool, and live agents serving it.
func (s *Store) PoolDemand(ctx context.Context, pool string, window time.Duration) (PoolDemand, error) {
	var d PoolDemand
	var claims int
	err := s.Pool.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM sandboxes WHERE pool=$1 AND claimed_at > now() - $2::interval),
			(SELECT count(*) FROM tasks t JOIN runs r ON r.id=t.run_id WHERE r.pool=$1 AND t.state='PENDING'),
			(SELECT count(*) FROM agents WHERE pool=$1)`, pool, window.String()).Scan(&claims, &d.Pending, &d.Agents)
	d.ClaimsPerSec = float64(claims) / window.Seconds()
	return d, err
}
