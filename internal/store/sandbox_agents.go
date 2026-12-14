package store

import (
	"context"
	"time"
)

// AgentAlive reports whether an agent has heartbeated within stale. An
// agent the database has never seen counts as dead.
func (s *Store) AgentAlive(ctx context.Context, id string, stale time.Duration) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM agents WHERE id=$1 AND heartbeat_at > now() - make_interval(secs => $2))`,
		id, stale.Seconds()).Scan(&ok)
	return ok, err
}
