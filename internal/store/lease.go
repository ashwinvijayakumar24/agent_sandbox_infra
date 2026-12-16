package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ---------------------------------------------------------------- leader election

// Leader holds the scheduler's advisory lock on a dedicated connection.
// Losing the connection loses leadership, which is exactly the semantics we
// want: Postgres releases the lock when the session ends.
type Leader struct {
	conn *pgx.Conn
}

// leaderLockClass is the first half of the leader lock's two-part key; the
// second half is a hash of the connection's schema. Advisory locks are
// database-wide, so a single constant key would make control planes in
// different schemas of one database (and parallel tests, which each use a
// schema) block each other's elections.
const leaderLockClass = 7710002

// TryLead attempts to become leader. It returns nil, nil if another
// scheduler holds the lock.
func TryLead(ctx context.Context, dsn string) (*Leader, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, err
	}
	var ok bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1::int4, hashtext(current_schema()))`, leaderLockClass).Scan(&ok); err != nil {
		_ = conn.Close(ctx)
		return nil, err
	}
	if !ok {
		_ = conn.Close(ctx)
		return nil, nil
	}
	return &Leader{conn: conn}, nil
}

// Check verifies the session holding the lock is still alive.
func (l *Leader) Check(ctx context.Context) error {
	_, err := l.conn.Exec(ctx, `SELECT 1`)
	return err
}

// Release gives up leadership.
func (l *Leader) Release(ctx context.Context) { _ = l.conn.Close(ctx) }

// ---------------------------------------------------------------- scheduling inputs

// Candidate is a pending task the scheduler may assign.
type Candidate struct {
	TaskID   string
	RunID    string
	Tenant   string
	Priority int
	Pool     string
	Queued   time.Time
}

// SchedState is everything one scheduling tick needs, read in one round of
// queries.
type SchedState struct {
	Candidates    []Candidate
	TenantWeight  map[string]float64
	TenantCap     map[string]int
	TenantActive  map[string]int
	RunCap        map[string]int
	RunActive     map[string]int
	WorkerFree    map[string]int // live worker id -> free slots
	WarmByPool    map[string]int
	PendingByPool map[string]int
	// ReserveWarm is set by the scheduler from its configuration: warm
	// sandboxes per pool that only interactive and RL work may take.
	ReserveWarm map[string]int
}

// LoadSchedState reads candidates (the oldest perTenant pending tasks of
// each tenant, highest priority first) and current usage.
func (s *Store) LoadSchedState(ctx context.Context, perTenant int, workerStale time.Duration) (SchedState, error) {
	st := SchedState{
		TenantWeight: map[string]float64{}, TenantCap: map[string]int{}, TenantActive: map[string]int{},
		RunCap: map[string]int{}, RunActive: map[string]int{}, WorkerFree: map[string]int{},
		WarmByPool: map[string]int{}, PendingByPool: map[string]int{},
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT t.id, t.run_id, t.tenant, t.priority, t.pool, t.queued_at
		FROM (SELECT DISTINCT tenant FROM tasks WHERE state='PENDING') ten
		CROSS JOIN LATERAL (
			SELECT id, run_id, tenant, priority, pool, queued_at FROM tasks
			WHERE state='PENDING' AND tenant = ten.tenant
			ORDER BY priority DESC, queued_at LIMIT $1) t`, perTenant)
	if err != nil {
		return st, err
	}
	st.Candidates, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Candidate, error) {
		var c Candidate
		err := r.Scan(&c.TaskID, &c.RunID, &c.Tenant, &c.Priority, &c.Pool, &c.Queued)
		return c, err
	})
	if err != nil {
		return st, err
	}
	type kv struct {
		q    string
		args []any
		f    func(pgx.Rows) error
	}
	queries := []kv{
		{`SELECT id, weight, max_concurrent FROM tenants`, nil, func(r pgx.Rows) error {
			var id string
			var w float64
			var c int
			if err := r.Scan(&id, &w, &c); err != nil {
				return err
			}
			st.TenantWeight[id], st.TenantCap[id] = w, c
			return nil
		}},
		{`SELECT t.tenant, t.run_id, count(*) FROM tasks t WHERE t.state IN ('ASSIGNED','RUNNING') GROUP BY 1, 2`, nil, func(r pgx.Rows) error {
			var ten, run string
			var n int
			if err := r.Scan(&ten, &run, &n); err != nil {
				return err
			}
			st.TenantActive[ten] += n
			st.RunActive[run] += n
			return nil
		}},
		{`SELECT id, max_concurrent FROM runs WHERE status='RUNNING' AND max_concurrent > 0`, nil, func(r pgx.Rows) error {
			var id string
			var c int
			if err := r.Scan(&id, &c); err != nil {
				return err
			}
			st.RunCap[id] = c
			return nil
		}},
		{`SELECT w.id, w.capacity - coalesce(a.n, 0) FROM workers w
			LEFT JOIN (SELECT worker_id, count(*) n FROM attempts WHERE state IN ('ASSIGNED','RUNNING') GROUP BY 1) a
			ON a.worker_id = w.id WHERE w.heartbeat_at > now() - $1::interval`, []any{workerStale.String()}, func(r pgx.Rows) error {
			var id string
			var free int
			if err := r.Scan(&id, &free); err != nil {
				return err
			}
			if free > 0 {
				st.WorkerFree[id] = free
			}
			return nil
		}},
		{`SELECT pool, count(*) FROM sandboxes WHERE state='warm' GROUP BY 1`, nil, func(r pgx.Rows) error {
			var p string
			var n int
			if err := r.Scan(&p, &n); err != nil {
				return err
			}
			st.WarmByPool[p] = n
			return nil
		}},
		{`SELECT pool, count(*) FROM tasks WHERE state='PENDING' GROUP BY 1`, nil, func(r pgx.Rows) error {
			var p string
			var n int
			if err := r.Scan(&p, &n); err != nil {
				return err
			}
			st.PendingByPool[p] = n
			return nil
		}},
	}
	for _, q := range queries {
		rows, err := s.Pool.Query(ctx, q.q, q.args...)
		if err != nil {
			return st, err
		}
		for rows.Next() {
			if err := q.f(rows); err != nil {
				rows.Close()
				return st, err
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return st, err
		}
	}
	return st, nil
}

// Decision assigns one task to one worker; the sandbox is claimed by Assign.
type Decision struct {
	TaskID   string
	RunID    string
	WorkerID string
	Pool     string
}

// Assignment is a committed decision.
type Assignment struct {
	TaskID    string
	Attempt   int
	WorkerID  string
	SandboxID string
}

// Assign commits decisions in one transaction: for each task still PENDING,
// it claims the oldest warm sandbox in the task's pool (SKIP LOCKED, so
// concurrent claimers never block each other), opens attempt k+1 with a
// lease, and moves the task to ASSIGNED. Tasks without a warm sandbox are
// skipped and stay PENDING.
func (s *Store) Assign(ctx context.Context, ds []Decision) ([]Assignment, error) {
	var out []Assignment
	err := s.tx(ctx, func(tx pgx.Tx) error {
		out = out[:0]
		byPool := map[string][]Decision{}
		for _, d := range ds {
			byPool[d.Pool] = append(byPool[d.Pool], d)
		}
		for pool, list := range byPool {
			sbs, err := claimable(ctx, tx, pool, list)
			if err != nil {
				return err
			}
			for i, d := range list {
				if sbs[i] == "" {
					continue // no sandbox this run may use; the task stays PENDING
				}
				var k int
				var hb float64
				err := tx.QueryRow(ctx, `UPDATE tasks t SET state='ASSIGNED', current_attempt=t.current_attempt+1, updated_at=now()
					FROM runs r WHERE t.id=$1 AND t.state='PENDING' AND r.id=t.run_id
					RETURNING t.current_attempt, r.heartbeat_s`, d.TaskID).Scan(&k, &hb)
				if errors.Is(err, pgx.ErrNoRows) {
					continue // cancelled or taken meanwhile; the sandbox stays warm
				}
				if err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `INSERT INTO attempts (task_id, attempt, worker_id, sandbox_id, state, lease_expires_at)
					VALUES ($1,$2,$3,$4,'ASSIGNED', now() + make_interval(secs => $5))`, d.TaskID, k, d.WorkerID, sbs[i], hb); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `UPDATE sandboxes SET state='claimed', task_id=$2, attempt=$3, claimed_at=now(), uses=uses+1 WHERE id=$1`,
					sbs[i], d.TaskID, k); err != nil {
					return err
				}
				out = append(out, Assignment{TaskID: d.TaskID, Attempt: k, WorkerID: d.WorkerID, SandboxID: sbs[i]})
			}
		}
		return nil
	})
	return out, err
}

// claimable locks one warm sandbox per decision, or "" where none is left.
// A decision first takes a sandbox reserved for its own run (in-run reuse),
// then an unreserved one; it never takes a sandbox reserved for another run.
func claimable(ctx context.Context, tx pgx.Tx, pool string, list []Decision) ([]string, error) {
	out := make([]string, len(list))
	byRun := map[string][]int{}
	for i, d := range list {
		if d.RunID != "" {
			byRun[d.RunID] = append(byRun[d.RunID], i)
		}
	}
	for run, idx := range byRun {
		rows, err := tx.Query(ctx, `SELECT id FROM sandboxes WHERE pool=$1 AND state='warm' AND reserved_run=$2
			ORDER BY ready_at LIMIT $3 FOR UPDATE SKIP LOCKED`, pool, run, len(idx))
		if err != nil {
			return nil, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		for j, id := range ids {
			out[idx[j]] = id
		}
	}
	need := 0
	for _, id := range out {
		if id == "" {
			need++
		}
	}
	if need == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT id FROM sandboxes WHERE pool=$1 AND state='warm' AND reserved_run IS NULL
		ORDER BY ready_at LIMIT $2 FOR UPDATE SKIP LOCKED`, pool, need)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	j := 0
	for i := range out {
		if out[i] == "" && j < len(ids) {
			out[i] = ids[j]
			j++
		}
	}
	return out, nil
}

// ---------------------------------------------------------------- failures and the reaper

// failAttempt ends attempt (task, k) with an infrastructure failure inside tx:
// the attempt gets endState, its sandbox is drained, and the task is requeued
// or, once its infra retry budget is spent, ERRORED with a result row. It is
// a no-op (fenced) if k is no longer the task's current attempt.
func failAttempt(ctx context.Context, tx pgx.Tx, taskID string, k int, endState, reason string) (requeued bool, err error) {
	var runID, state string
	var cur, failures, budget int
	err = tx.QueryRow(ctx, `SELECT t.run_id, t.state, t.current_attempt, t.infra_failures, r.infra_retries
		FROM tasks t JOIN runs r ON r.id=t.run_id WHERE t.id=$1 FOR UPDATE OF t`, taskID).
		Scan(&runID, &state, &cur, &failures, &budget)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE attempts SET state=$3, failure=$4, finished_at=now()
		WHERE task_id=$1 AND attempt=$2 AND state IN ('ASSIGNED','RUNNING')`, taskID, k, endState, reason); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE sandboxes SET state='draining', released_at=now()
		WHERE task_id=$1 AND attempt=$2 AND state='claimed'`, taskID, k); err != nil {
		return false, err
	}
	if cur != k || (state != Assigned && state != Running) {
		return false, ErrFenced
	}
	failures++
	if failures > budget {
		if _, err := tx.Exec(ctx, `UPDATE tasks SET state='ERRORED', infra_failures=$2, updated_at=now() WHERE id=$1`, taskID, failures); err != nil {
			return false, err
		}
		out := []byte(fmt.Sprintf(`{"error": %q}`, reason))
		return false, insertResult(ctx, tx, runID, taskID, k, Errored, nil, out)
	}
	_, err = tx.Exec(ctx, `UPDATE tasks SET state='PENDING', infra_failures=$2, queued_at=now(), updated_at=now() WHERE id=$1`, taskID, failures)
	return err == nil, err
}

// ReapStats counts what one reaper pass did.
type ReapStats struct {
	LeasesExpired   int
	Requeued        int
	Errored         int
	TimedOut        int
	DeadAgents      int
	DeadSandboxes   int
	ExpiredSessions int
}

// Reap expires lost leases, times out over-long tasks, and declares the
// sandboxes of silent agents dead. It processes at most limit attempts per
// pass so one pass stays short.
func (s *Store) Reap(ctx context.Context, agentStale time.Duration, limit int) (ReapStats, error) {
	var rs ReapStats
	// 1. Agents that stopped heartbeating: their sandboxes are gone.
	err := s.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE sandboxes SET state='dead', released_at=now()
			WHERE state IN ('creating','warm','draining') AND agent_id IN
			(SELECT id FROM agents WHERE heartbeat_at < now() - $1::interval)`, agentStale.String())
		if err != nil {
			return err
		}
		rs.DeadSandboxes = int(tag.RowsAffected())
		rows, err := tx.Query(ctx, `SELECT a.task_id, a.attempt FROM attempts a JOIN sandboxes s ON s.id=a.sandbox_id
			WHERE a.state IN ('ASSIGNED','RUNNING') AND s.agent_id IN
			(SELECT id FROM agents WHERE heartbeat_at < now() - $1::interval) LIMIT $2`, agentStale.String(), limit)
		if err != nil {
			return err
		}
		type ta struct {
			t string
			k int
		}
		lost, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ta, error) {
			var x ta
			return x, r.Scan(&x.t, &x.k)
		})
		if err != nil {
			return err
		}
		for _, x := range lost {
			req, err := failAttempt(ctx, tx, x.t, x.k, "LOST", "node agent lost")
			if err != nil && !errors.Is(err, ErrFenced) {
				return err
			}
			if req {
				rs.Requeued++
			} else if err == nil {
				rs.Errored++
			}
			rs.LeasesExpired++
		}
		tag, err = tx.Exec(ctx, `UPDATE sandboxes SET state='dead', released_at=now() WHERE state='claimed' AND agent_id IN
			(SELECT id FROM agents WHERE heartbeat_at < now() - $1::interval)`, agentStale.String())
		if err != nil {
			return err
		}
		rs.DeadSandboxes += int(tag.RowsAffected())
		tag, err = tx.Exec(ctx, `DELETE FROM agents WHERE heartbeat_at < now() - $1::interval`, agentStale.String())
		rs.DeadAgents = int(tag.RowsAffected())
		return err
	})
	if err != nil {
		return rs, err
	}
	// 2. Expired leases.
	err = s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT task_id, attempt FROM attempts WHERE state IN ('ASSIGNED','RUNNING')
			AND lease_expires_at < now() ORDER BY lease_expires_at LIMIT $1 FOR UPDATE SKIP LOCKED`, limit)
		if err != nil {
			return err
		}
		type ta struct {
			t string
			k int
		}
		exp, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ta, error) {
			var x ta
			return x, r.Scan(&x.t, &x.k)
		})
		if err != nil {
			return err
		}
		for _, x := range exp {
			req, err := failAttempt(ctx, tx, x.t, x.k, "LOST", "lease expired")
			if err != nil && !errors.Is(err, ErrFenced) {
				return err
			}
			rs.LeasesExpired++
			if req {
				rs.Requeued++
			} else if err == nil {
				rs.Errored++
			}
		}
		return nil
	})
	if err != nil {
		return rs, err
	}
	// Reuse housekeeping: warm sandboxes reserved for a run that has ended,
	// and resets that never completed (the worker died mid-reset), drain.
	if _, err := s.Pool.Exec(ctx, `UPDATE sandboxes s SET state='draining', released_at=now()
		WHERE (s.state='warm' AND s.reserved_run IS NOT NULL AND s.reserved_run NOT LIKE 'rk:%'
		       AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.id=s.reserved_run AND r.status='RUNNING'))
		   OR (s.state='resetting' AND s.released_at < now() - interval '60 seconds')`); err != nil {
		return rs, err
	}
	if err := s.tx(ctx, func(tx pgx.Tx) error {
		n, err := reapSessions(ctx, tx)
		rs.ExpiredSessions = n
		return err
	}); err != nil {
		return rs, err
	}
	// 3. Tasks over their run's task timeout (the task's fault, not retried).
	err = s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT a.task_id, a.attempt, t.run_id FROM attempts a
			JOIN tasks t ON t.id=a.task_id JOIN runs r ON r.id=t.run_id
			WHERE a.state='RUNNING' AND a.started_at < now() - make_interval(secs => r.task_timeout_s)
			AND t.current_attempt=a.attempt LIMIT $1 FOR UPDATE OF t SKIP LOCKED`, limit)
		if err != nil {
			return err
		}
		type tr struct {
			t, run string
			k      int
		}
		over, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (tr, error) {
			var x tr
			return x, r.Scan(&x.t, &x.k, &x.run)
		})
		if err != nil {
			return err
		}
		for _, x := range over {
			if _, err := tx.Exec(ctx, `UPDATE tasks SET state='TIMED_OUT', updated_at=now() WHERE id=$1`, x.t); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE attempts SET state='SUPERSEDED', failure='task timeout', finished_at=now() WHERE task_id=$1 AND attempt=$2`, x.t, x.k); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE sandboxes SET state='draining', released_at=now() WHERE task_id=$1 AND attempt=$2 AND state='claimed'`, x.t, x.k); err != nil {
				return err
			}
			if err := insertResult(ctx, tx, x.run, x.t, x.k, TimedOut, nil, []byte(`{"error":"task timeout"}`)); err != nil {
				return err
			}
			rs.TimedOut++
		}
		return nil
	})
	return rs, err
}

// ---------------------------------------------------------------- worker side

// Work is an assignment as a worker sees it.
type Work struct {
	TaskID       string
	Attempt      int
	RunID        string
	Spec         []byte
	SandboxID    string
	Endpoint     string
	HeartbeatS   float64
	TaskTimeoutS float64
	AssignedAt   time.Time
}

// HeartbeatWorker registers or refreshes a worker.
func (s *Store) HeartbeatWorker(ctx context.Context, id, node string, capacity int) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO workers (id, node, capacity) VALUES ($1,$2,$3)
		ON CONFLICT (id) DO UPDATE SET heartbeat_at=now(), capacity=$3`, id, node, capacity)
	return err
}

// RemoveWorker deletes a worker row on clean shutdown.
func (s *Store) RemoveWorker(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM workers WHERE id=$1`, id)
	return err
}

// PollAssigned returns attempts assigned to a worker that it has not started.
func (s *Store) PollAssigned(ctx context.Context, workerID string) ([]Work, error) {
	rows, err := s.Pool.Query(ctx, `SELECT a.task_id, a.attempt, t.run_id, coalesce(t.spec, ts.body), a.sandbox_id, s.endpoint, r.heartbeat_s, r.task_timeout_s, a.assigned_at
		FROM attempts a JOIN tasks t ON t.id=a.task_id JOIN runs r ON r.id=t.run_id JOIN sandboxes s ON s.id=a.sandbox_id
		LEFT JOIN task_specs ts ON ts.hash=t.spec_ref
		WHERE a.worker_id=$1 AND a.state='ASSIGNED'`, workerID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Work, error) {
		var w Work
		err := r.Scan(&w.TaskID, &w.Attempt, &w.RunID, &w.Spec, &w.SandboxID, &w.Endpoint, &w.HeartbeatS, &w.TaskTimeoutS, &w.AssignedAt)
		return w, err
	})
}

// fenced updates must change exactly one row or the attempt has lost the task.
func one(tag pgconn.CommandTag, err error) error {
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrFenced
	}
	return nil
}

// StartAttempt moves an assigned attempt to RUNNING and renews its lease.
func (s *Store) StartAttempt(ctx context.Context, w Work) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if err := one(tx.Exec(ctx, `UPDATE tasks SET state='RUNNING', updated_at=now()
			WHERE id=$1 AND current_attempt=$2 AND state='ASSIGNED'`, w.TaskID, w.Attempt)); err != nil {
			return err
		}
		return one(tx.Exec(ctx, `UPDATE attempts SET state='RUNNING', started_at=now(),
			lease_expires_at = now() + make_interval(secs => $3)
			WHERE task_id=$1 AND attempt=$2 AND state='ASSIGNED'`, w.TaskID, w.Attempt, w.HeartbeatS))
	})
}

// Heartbeat extends the lease of a running attempt. ErrFenced means the
// worker must stop: the lease expired and the task was reassigned, or it was
// cancelled.
func (s *Store) Heartbeat(ctx context.Context, taskID string, k int, leaseS float64) error {
	return one(s.Pool.Exec(ctx, `UPDATE attempts a SET lease_expires_at = now() + make_interval(secs => $3)
		FROM tasks t WHERE a.task_id=$1 AND a.attempt=$2 AND a.state='RUNNING'
		AND t.id=a.task_id AND t.current_attempt=$2 AND t.state='RUNNING'`, taskID, k, leaseS))
}

// Commit records attempt k's result if and only if k still owns the task.
// state must be SUCCEEDED or FAILED (a valid result either way). A rejected
// commit is recorded in rejected_commits and returns ErrFenced.
func (s *Store) Commit(ctx context.Context, taskID string, k int, state string, score *float64, output, timings []byte) (kept bool, err error) {
	if state != Succeeded && state != Failed {
		return false, fmt.Errorf("store: commit state %q", state)
	}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		kept = false
		var runID, cur string
		var ca int
		err := tx.QueryRow(ctx, `SELECT run_id, state, current_attempt FROM tasks WHERE id=$1 FOR UPDATE`, taskID).Scan(&runID, &cur, &ca)
		if err != nil {
			return err
		}
		if ca != k || cur != Running {
			return ErrFenced
		}
		if err := insertResult(ctx, tx, runID, taskID, k, state, score, output); err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "23505" { // unique violation: a result already exists
				return ErrFenced
			}
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tasks SET state=$2, updated_at=now() WHERE id=$1`, taskID, state); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE attempts SET state='COMMITTED', finished_at=now(), timings=$3 WHERE task_id=$1 AND attempt=$2`,
			taskID, k, timings); err != nil {
			return err
		}
		// With in-run reuse on and uses left, the sandbox goes to
		// 'resetting': the worker resets it and returns it to the pool for
		// this run only. Otherwise it drains and is destroyed.
		var next string
		err = tx.QueryRow(ctx, `UPDATE sandboxes s SET
				state = CASE WHEN r.reuse_max > 0 AND s.uses < r.reuse_max THEN 'resetting' ELSE 'draining' END,
				reserved_run = CASE WHEN r.reuse_max > 0 AND s.uses < r.reuse_max THEN r.id ELSE s.reserved_run END,
				released_at = now()
			FROM runs r WHERE s.task_id=$1 AND s.attempt=$2 AND s.state='claimed' AND r.id=$3
			RETURNING s.state`, taskID, k, runID).Scan(&next)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // the sandbox was already declared dead
		}
		kept = next == "resetting"
		return err
	})
	if errors.Is(err, ErrFenced) {
		_, _ = s.Pool.Exec(ctx, `INSERT INTO rejected_commits (task_id, attempt, reason) VALUES ($1,$2,'fenced')`, taskID, k)
	}
	return kept, err
}

// ReturnSandbox puts a reset sandbox back in the warm pool, reserved for
// the run it served. If that run is no longer running, the sandbox drains.
func (s *Store) ReturnSandbox(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE sandboxes s SET
			state = CASE WHEN EXISTS (SELECT 1 FROM runs r WHERE r.id = s.reserved_run AND r.status = 'RUNNING') THEN 'warm' ELSE 'draining' END,
			task_id = NULL, attempt = NULL, ready_at = now()
		WHERE id=$1 AND state='resetting'`, id)
	return err
}

// DrainSandbox sends a sandbox to be destroyed (for example, after a failed
// reset).
func (s *Store) DrainSandbox(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE sandboxes SET state='draining', released_at=now() WHERE id=$1 AND state IN ('resetting','warm')`, id)
	return err
}

// InfraFail ends attempt k with an infrastructure failure reported by the
// worker (for example, the sandbox became unreachable).
func (s *Store) InfraFail(ctx context.Context, taskID string, k int, reason string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		_, err := failAttempt(ctx, tx, taskID, k, "INFRA_FAILED", reason)
		return err
	})
}

// ---------------------------------------------------------------- pool manager side

// HeartbeatAgent registers or refreshes a node agent / pool manager.
func (s *Store) HeartbeatAgent(ctx context.Context, id, backend, pool, node string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO agents (id, backend, pool, node) VALUES ($1,$2,$3,$4)
		ON CONFLICT (id) DO UPDATE SET heartbeat_at=now()`, id, backend, pool, node)
	return err
}

// SandboxRow is a sandbox as a pool manager sees it.
type SandboxRow struct {
	ID       string
	State    string
	Endpoint string
	// Reserved is set for a reused sandbox held for one run (in-run reuse).
	// Sandboxes held for a RunOnce reuse key ("rk:...") are not Reserved:
	// they count toward the pool's target, because reuse-key reservations
	// grow with client concurrency and would otherwise grow the pool with it
	// (139 sandboxes on a node with target 8, on 2026-12-14).
	Reserved bool
}

// InsertSandbox records a sandbox being created.
func (s *Store) InsertSandbox(ctx context.Context, id, agentID, backend, pool, node string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO sandboxes (id, agent_id, backend, pool, node, state) VALUES ($1,$2,$3,$4,$5,'creating')`,
		id, agentID, backend, pool, node)
	return err
}

// MarkWarm publishes a ready sandbox to the claim path.
func (s *Store) MarkWarm(ctx context.Context, id, endpoint string, createS float64) error {
	return one(s.Pool.Exec(ctx, `UPDATE sandboxes SET state='warm', endpoint=$2, ready_at=now(), create_s=$3
		WHERE id=$1 AND state='creating'`, id, endpoint, createS))
}

// AgentSandboxes lists an agent's sandboxes that are not dead.
func (s *Store) AgentSandboxes(ctx context.Context, agentID string) ([]SandboxRow, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, state, endpoint, reserved_run IS NOT NULL AND reserved_run NOT LIKE 'rk:%' FROM sandboxes WHERE agent_id=$1 AND state <> 'dead'`, agentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (SandboxRow, error) {
		var x SandboxRow
		return x, r.Scan(&x.ID, &x.State, &x.Endpoint, &x.Reserved)
	})
}

// MarkDead records that a sandbox no longer exists. If an attempt was using
// it, that attempt fails as an infrastructure error and the task is retried.
func (s *Store) MarkDead(ctx context.Context, id, reason string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var task *string
		var k *int
		var state string
		err := tx.QueryRow(ctx, `SELECT state, task_id, attempt FROM sandboxes WHERE id=$1 FOR UPDATE`, id).Scan(&state, &task, &k)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // an orphan with no row
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE sandboxes SET state='dead', released_at=coalesce(released_at, now()) WHERE id=$1`, id); err != nil {
			return err
		}
		if state == "claimed" && task != nil && k != nil {
			if _, err := failAttempt(ctx, tx, *task, *k, "INFRA_FAILED", reason); err != nil && !errors.Is(err, ErrFenced) {
				return err
			}
		}
		return nil
	})
}

// Counts returns sandbox counts by state for an agent.
func (s *Store) Counts(ctx context.Context, agentID string) (map[string]int, error) {
	rows, err := s.Pool.Query(ctx, `SELECT state, count(*) FROM sandboxes WHERE agent_id=$1 GROUP BY 1`, agentID)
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

// Integrity is the post-run check of docs/PLAN.md section 2.4.
type Integrity struct {
	Tasks           int
	Results         int
	NonTerminal     int
	DuplicateResult int // results minus distinct tasks with results; must be 0
	Rejected        int
}

// CheckRun verifies a run: every task terminal, one result per task.
func (s *Store) CheckRun(ctx context.Context, runID string) (Integrity, error) {
	var in Integrity
	err := s.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM tasks WHERE run_id=$1),
		(SELECT count(*) FROM results WHERE run_id=$1),
		(SELECT count(*) FROM tasks WHERE run_id=$1 AND state IN ('PENDING','ASSIGNED','RUNNING')),
		(SELECT count(*) - count(DISTINCT task_id) FROM results WHERE run_id=$1),
		(SELECT count(*) FROM rejected_commits rc JOIN tasks t ON t.id=rc.task_id WHERE t.run_id=$1)`, runID).
		Scan(&in.Tasks, &in.Results, &in.NonTerminal, &in.DuplicateResult, &in.Rejected)
	return in, err
}
