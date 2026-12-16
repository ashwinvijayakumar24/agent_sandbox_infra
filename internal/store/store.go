// Package store holds every SQL statement of the control plane. The lease,
// fencing and commit protocol of docs/PLAN.md section 2.4 lives here, in one
// place, so the scheduler, workers, API server and pool managers cannot
// disagree about it.
package store

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Task states.
const (
	Pending   = "PENDING"
	Assigned  = "ASSIGNED"
	Running   = "RUNNING"
	Succeeded = "SUCCEEDED"
	Failed    = "FAILED"
	Errored   = "ERRORED"
	TimedOut  = "TIMED_OUT"
	Cancelled = "CANCELLED"
)

// ErrFenced means the caller's attempt no longer owns the task: a newer
// attempt exists or the task already finished.
var ErrFenced = errors.New("store: attempt is no longer current (fenced)")

// Store wraps a connection pool.
type Store struct {
	Pool *pgxpool.Pool
}

// Open connects and applies migrations.
func Open(ctx context.Context, dsn string, maxConns int32) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	if maxConns > 0 {
		cfg.MaxConns = maxConns
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	s := &Store{Pool: pool}
	if err := s.Migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the pool.
func (s *Store) Close() { s.Pool.Close() }

// Migrate applies the embedded migrations in name order. Each file is
// idempotent, and an advisory lock keeps concurrent starters from racing.
func (s *Store) Migrate(ctx context.Context) error {
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock(7710001)"); err != nil {
		return err
	}
	defer func() { _, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock(7710001)") }()
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, n := range names {
		b, err := migrations.ReadFile("migrations/" + n)
		if err != nil {
			return err
		}
		if _, err := conn.Exec(ctx, string(b)); err != nil {
			return fmt.Errorf("migration %s: %w", n, err)
		}
	}
	return nil
}

// tx runs f in a transaction.
func (s *Store) tx(ctx context.Context, f func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.Pool, f)
}

// ---------------------------------------------------------------- runs

// RunSpec is what SubmitRun stores.
type RunSpec struct {
	ID              string
	ClientRequestID string
	Tenant          string
	Kind            string
	Priority        int
	Pool            string
	Spec            []byte // JSON
	MaxConcurrent   int
	InfraRetries    int
	HeartbeatS      float64
	TaskTimeoutS    float64
	// ReuseMax > 0 turns on in-run reuse: a sandbox may serve up to this
	// many tasks of the run, reset in between. 0 means a fresh sandbox per
	// task (the default and the safe choice).
	ReuseMax int
	Tasks    [][]byte // JSON spec per task
	// ExpectTasks, if larger than len(Tasks), keeps the run open until
	// that many tasks exist and finish; the rest arrive by AppendTasks.
	ExpectTasks int
}

// CreateRun inserts a run and its tasks. If ClientRequestID was seen before,
// it returns the existing run id and created=false (idempotent submit).
func (s *Store) CreateRun(ctx context.Context, r RunSpec) (id string, created bool, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if r.ClientRequestID != "" {
			var existing string
			e := tx.QueryRow(ctx, `SELECT id FROM runs WHERE client_request_id = $1`, r.ClientRequestID).Scan(&existing)
			if e == nil {
				id = existing
				return nil
			}
			if !errors.Is(e, pgx.ErrNoRows) {
				return e
			}
		}
		var crid any
		if r.ClientRequestID != "" {
			crid = r.ClientRequestID
		}
		if r.Spec == nil {
			r.Spec = []byte("{}")
		}
		if _, e := tx.Exec(ctx, `INSERT INTO runs (id, client_request_id, tenant, kind, priority, pool, spec,
			max_concurrent, infra_retries, heartbeat_s, task_timeout_s, n_tasks, reuse_max)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			r.ID, crid, r.Tenant, r.Kind, r.Priority, r.Pool, r.Spec, r.MaxConcurrent, r.InfraRetries,
			r.HeartbeatS, r.TaskTimeoutS, max(len(r.Tasks), r.ExpectTasks), r.ReuseMax); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `INSERT INTO tenants (id) VALUES ($1) ON CONFLICT DO NOTHING`, r.Tenant); e != nil {
			return e
		}
		if e := insertTasks(ctx, tx, r.ID, 0, r.Tenant, r.Priority, r.Pool, r.Tasks); e != nil {
			return e
		}
		id, created = r.ID, true
		return nil
	})
	return id, created, err
}

// RunStatus summarizes a run.
type RunStatus struct {
	ID       string
	Tenant   string
	Kind     string
	Status   string
	NTasks   int
	ByState  map[string]int
	Results  int64
	Created  time.Time
	Finished *time.Time
}

// GetRun returns a run's counts by state.
func (s *Store) GetRun(ctx context.Context, id string) (RunStatus, error) {
	var rs RunStatus
	err := s.Pool.QueryRow(ctx, `SELECT id, tenant, kind, status, n_tasks, next_seq, created_at, finished_at FROM runs WHERE id=$1`, id).
		Scan(&rs.ID, &rs.Tenant, &rs.Kind, &rs.Status, &rs.NTasks, &rs.Results, &rs.Created, &rs.Finished)
	if err != nil {
		return rs, err
	}
	rs.ByState = map[string]int{}
	rows, err := s.Pool.Query(ctx, `SELECT state, count(*) FROM tasks WHERE run_id=$1 GROUP BY state`, id)
	if err != nil {
		return rs, err
	}
	defer rows.Close()
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return rs, err
		}
		rs.ByState[st] = n
	}
	return rs, rows.Err()
}

// CancelRun cancels every non-terminal task of a run. Running attempts find
// out at their next heartbeat (the fencing check fails) and stop.
//
// It works in short chunks, each its own transaction, and skips task rows
// another transaction holds (a worker committing). One transaction over the
// whole run held every task row and the run row (its result cursor) until it
// finished: on PACE, cancelling 3 runs of ~47,000 pending tasks blocked every
// worker commit for ~100 s, so no slot freed and an RL burst waited 106 s.
// The run is marked CANCELLED in the chunk that finds nothing left to cancel.
func (s *Store) CancelRun(ctx context.Context, id string) error {
	const chunk = 1000
	for {
		var n, left int
		err := s.tx(ctx, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `WITH c AS (
					SELECT id FROM tasks WHERE run_id=$1 AND state IN ('PENDING','ASSIGNED','RUNNING')
					ORDER BY id LIMIT $2 FOR UPDATE SKIP LOCKED)
				UPDATE tasks t SET state='CANCELLED', updated_at=now() FROM c WHERE t.id=c.id
				RETURNING t.id, t.current_attempt`, id, chunk)
			if err != nil {
				return err
			}
			var ids []string
			var atts []int32
			for rows.Next() {
				var tid string
				var a int32
				if err := rows.Scan(&tid, &a); err != nil {
					return err
				}
				ids, atts = append(ids, tid), append(atts, a)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			n = len(ids)
			if n > 0 {
				// One cursor allocation for the chunk, under the run-row
				// lock, so a streaming reader still never sees a gap.
				var last int64
				if err := tx.QueryRow(ctx, `UPDATE runs SET next_seq = next_seq + $2 WHERE id=$1 RETURNING next_seq`,
					id, n).Scan(&last); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `INSERT INTO results (task_id, run_id, seq, attempt, state, score, output)
					SELECT u.tid, $1, $2::bigint + u.ord, u.att, $5, NULL, NULL
					FROM unnest($3::text[], $4::int[]) WITH ORDINALITY AS u(tid, att, ord)`,
					id, last-int64(n), ids, atts, Cancelled)
				return err
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM tasks WHERE run_id=$1 AND state IN ('PENDING','ASSIGNED','RUNNING')`,
				id).Scan(&left); err != nil {
				return err
			}
			if left == 0 {
				_, err := tx.Exec(ctx, `UPDATE runs SET status='CANCELLED', finished_at=now() WHERE id=$1`, id)
				return err
			}
			return nil
		})
		if err != nil {
			return err
		}
		if n == 0 && left == 0 {
			return nil
		}
		if n == 0 { // only rows another transaction holds are left
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
}

// insertResult allocates the run's next cursor value and inserts the result.
// Locking the run row serializes seq allocation with the insert, so a
// streaming reader never sees seq N+1 before N is visible.
func insertResult(ctx context.Context, tx pgx.Tx, runID, taskID string, attempt int, state string, score *float64, output []byte) error {
	var seq int64
	if err := tx.QueryRow(ctx, `UPDATE runs SET next_seq = next_seq + 1 WHERE id=$1 RETURNING next_seq`, runID).Scan(&seq); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO results (task_id, run_id, seq, attempt, state, score, output)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, taskID, runID, seq, attempt, state, score, output)
	if err != nil {
		return err
	}
	// Mark the run finished when its last task gets a result.
	_, err = tx.Exec(ctx, `UPDATE runs SET status='DONE', finished_at=now()
		WHERE id=$1 AND status='RUNNING' AND next_seq >= n_tasks`, runID)
	return err
}

// Result is one committed task result.
type Result struct {
	Seq     int64
	TaskID  string
	Attempt int
	State   string
	Score   *float64
	Output  []byte
	At      time.Time
}

// ResultsAfter returns up to limit results of a run with seq > after.
func (s *Store) ResultsAfter(ctx context.Context, runID string, after int64, limit int) ([]Result, error) {
	rows, err := s.Pool.Query(ctx, `SELECT seq, task_id, attempt, state, score, output, created_at FROM results
		WHERE run_id=$1 AND seq > $2 ORDER BY seq LIMIT $3`, runID, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Result, error) {
		var x Result
		err := r.Scan(&x.Seq, &x.TaskID, &x.Attempt, &x.State, &x.Score, &x.Output, &x.At)
		return x, err
	})
}

// AppendTasks adds tasks to a run that is still RUNNING, continuing its
// task indexes, so a client can submit work over time (an open-loop arrival
// process) instead of all at once. It returns ErrRunClosed if the run has
// finished or was cancelled.
func (s *Store) AppendTasks(ctx context.Context, runID string, tasks [][]byte) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var tenant, pool string
		var prio int
		err := tx.QueryRow(ctx, `SELECT tenant, priority, pool FROM runs WHERE id=$1 AND status='RUNNING' FOR UPDATE`, runID).
			Scan(&tenant, &prio, &pool)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRunClosed
		}
		if err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tasks WHERE run_id=$1`, runID).Scan(&n); err != nil {
			return err
		}
		if err := insertTasks(ctx, tx, runID, n, tenant, prio, pool, tasks); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE runs SET n_tasks = greatest(n_tasks, $2) WHERE id=$1`, runID, n+len(tasks))
		return err
	})
}

// insertTasks adds tasks idx first.. of a run. Each distinct spec is stored
// once in task_specs, keyed by the SHA-256 of its bytes, and a task holds
// only the key: a replay run that cycles 2,000 episodes through 50,000 tasks
// writes each 42 KB episode once instead of 25 times. Specs go through a
// temporary table so a spec another run already stored is skipped (ON
// CONFLICT DO NOTHING), which also makes concurrent submitters safe.
func insertTasks(ctx context.Context, tx pgx.Tx, runID string, first int, tenant string, prio int, pool string, tasks [][]byte) error {
	if len(tasks) == 0 {
		return nil
	}
	refs := make([]string, len(tasks))
	seen := make(map[string]bool, len(tasks))
	var specs [][]any
	for i, t := range tasks {
		sum := sha256.Sum256(t)
		h := hex.EncodeToString(sum[:])
		refs[i] = h
		if !seen[h] {
			seen[h] = true
			specs = append(specs, []any{h, t})
		}
	}
	if _, err := tx.Exec(ctx, `CREATE TEMP TABLE task_specs_in (hash text, body jsonb) ON COMMIT DROP`); err != nil {
		return err
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"task_specs_in"}, []string{"hash", "body"}, pgx.CopyFromRows(specs)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO task_specs (hash, body) SELECT hash, body FROM task_specs_in
		ON CONFLICT (hash) DO NOTHING`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DROP TABLE task_specs_in`); err != nil {
		return err
	}
	rows := make([][]any, len(tasks))
	for i := range tasks {
		rows[i] = []any{fmt.Sprintf("%s/%06d", runID, first+i), runID, first + i, tenant, prio, pool, refs[i]}
	}
	_, err := tx.CopyFrom(ctx, pgx.Identifier{"tasks"},
		[]string{"id", "run_id", "idx", "tenant", "priority", "pool", "spec_ref"}, pgx.CopyFromRows(rows))
	return err
}

// ErrRunClosed means the run is no longer accepting tasks.
var ErrRunClosed = errors.New("store: run is finished or cancelled")
