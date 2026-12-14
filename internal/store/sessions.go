package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrNoSandbox means no warm sandbox was free to claim.
var ErrNoSandbox = errors.New("store: no warm sandbox")

// ErrSessionGone means a session is closed or expired.
var ErrSessionGone = errors.New("store: session closed or expired")

// Session is a claimed sandbox held for a caller.
type Session struct {
	ID        string
	SandboxID string
	Endpoint  string
	// Reused is set when the sandbox came from the caller's reuse key.
	Reused bool
}

// ClaimSession claims one warm sandbox of pool for a new session. With a
// reuse key it first takes a sandbox reserved for that key. It never takes
// a sandbox reserved for a run or another key.
func (s *Store) ClaimSession(ctx context.Context, id, tenant, pool, reuseKey string, ttl time.Duration) (Session, error) {
	out := Session{ID: id}
	err := s.tx(ctx, func(tx pgx.Tx) error {
		q := `SELECT id, endpoint, reserved_run IS NOT NULL FROM sandboxes
			WHERE pool=$1 AND state='warm' AND (reserved_run IS NULL OR reserved_run = $2)
			ORDER BY (reserved_run IS NULL), ready_at LIMIT 1 FOR UPDATE SKIP LOCKED`
		key := ""
		if reuseKey != "" {
			key = "rk:" + reuseKey
		}
		err := tx.QueryRow(ctx, q, pool, key).Scan(&out.SandboxID, &out.Endpoint, &out.Reused)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoSandbox
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE sandboxes SET state='claimed', session_id=$2, claimed_at=now(), uses=uses+1 WHERE id=$1`,
			out.SandboxID, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO sessions (id, tenant, pool, sandbox_id, endpoint, ttl_s, expires_at)
			VALUES ($1,$2,$3,$4,$5,$6, now() + make_interval(secs => $6))`, id, tenant, pool, out.SandboxID, out.Endpoint, ttl.Seconds())
		return err
	})
	return out, err
}

// TouchSession extends an open session and returns its endpoint.
func (s *Store) TouchSession(ctx context.Context, id string) (string, error) {
	var ep string
	err := s.Pool.QueryRow(ctx, `UPDATE sessions SET expires_at = now() + make_interval(secs => ttl_s)
		WHERE id=$1 AND closed_at IS NULL AND expires_at > now() RETURNING endpoint`, id).Scan(&ep)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrSessionGone
	}
	return ep, err
}

// CloseSession ends a session. Its sandbox drains, unless keep is set
// (after a successful reset for a reuse key), in which case it returns to
// the warm pool reserved for that key for up to idle, as long as it has
// uses left under reuseMax.
func (s *Store) CloseSession(ctx context.Context, id, reuseKey string, reuseMax int, idle time.Duration) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var sb string
		err := tx.QueryRow(ctx, `UPDATE sessions SET closed_at=now() WHERE id=$1 AND closed_at IS NULL RETURNING sandbox_id`, id).Scan(&sb)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // already closed or reaped
		}
		if err != nil {
			return err
		}
		if reuseKey != "" && reuseMax > 0 {
			tag, err := tx.Exec(ctx, `UPDATE sandboxes SET state='warm', session_id=NULL, ready_at=now(),
					reserved_run=$2, reserved_until=now() + make_interval(secs => $3)
				WHERE id=$1 AND state='claimed' AND uses < $4`, sb, "rk:"+reuseKey, idle.Seconds(), reuseMax)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 1 {
				return nil
			}
		}
		_, err = tx.Exec(ctx, `UPDATE sandboxes SET state='draining', released_at=now(), session_id=NULL WHERE id=$1 AND state='claimed'`, sb)
		return err
	})
}

// EvictReservation drains the least recently released warm sandbox held for
// a reuse key other than exceptKey, so the pool manager replaces it with a
// fresh one. A caller that finds no free sandbox uses it: reuse-key
// reservations count toward the pool's target, so without eviction one busy
// key could hold every sandbox. The evicted sandbox is destroyed, never
// handed to another key. It reports whether one was evicted.
func (s *Store) EvictReservation(ctx context.Context, pool, exceptKey string) (bool, error) {
	except := ""
	if exceptKey != "" {
		except = "rk:" + exceptKey
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE sandboxes SET state='draining', released_at=now()
		WHERE id = (SELECT id FROM sandboxes WHERE pool=$1 AND state='warm' AND reserved_run LIKE 'rk:%' AND reserved_run <> $2
			ORDER BY ready_at LIMIT 1 FOR UPDATE SKIP LOCKED)`, pool, except)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// AnyWarmEndpoint returns the endpoint of some warm sandbox in pool, for a
// capability probe that does not claim it.
func (s *Store) AnyWarmEndpoint(ctx context.Context, pool string) (string, error) {
	var ep string
	err := s.Pool.QueryRow(ctx, `SELECT endpoint FROM sandboxes WHERE pool=$1 AND state='warm' ORDER BY ready_at DESC LIMIT 1`, pool).Scan(&ep)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNoSandbox
	}
	return ep, err
}

// reapSessions closes expired sessions and drains their sandboxes, and
// drains key-reserved sandboxes idle past their reservation.
func reapSessions(ctx context.Context, tx pgx.Tx) (int, error) {
	tag, err := tx.Exec(ctx, `WITH expired AS (
			UPDATE sessions SET closed_at=now() WHERE closed_at IS NULL AND expires_at < now() RETURNING sandbox_id)
		UPDATE sandboxes SET state='draining', released_at=now(), session_id=NULL
		WHERE id IN (SELECT sandbox_id FROM expired) AND state='claimed'`)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE sandboxes SET state='draining', released_at=now()
		WHERE state='warm' AND reserved_run LIKE 'rk:%' AND reserved_until < now()`); err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}
