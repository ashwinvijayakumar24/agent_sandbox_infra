package api

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/metrics"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/store"
)

// claimQueue serves sandbox claims for one pool in arrival order.
//
// The first version let every waiting request poll the database with its
// own backoff (up to 200 ms). The M6 PACE benchmark showed what that costs:
// a freed sandbox sat idle until some poller happened to wake (throughput
// 43 executions/s where the same 24 cores do 57), and unlucky requests kept
// losing the race (p99 latency 12.4 s versus 4.5 s locally). Here one
// dispatcher claims for the waiters in order. It is woken at once when
// this server releases a sandbox, and otherwise retries every few
// milliseconds while anyone waits.
type claimQueue struct {
	s    *store.Store
	pool string

	mu        sync.Mutex
	waiters   []*waiter
	running   bool
	kick      chan struct{}
	lastEvict time.Time // throttles eviction attempts that find nothing
}

type waiter struct {
	tenant, key string
	ttl         time.Duration
	done        chan claimed
	gone        bool // the caller gave up; skip it
	evicted     bool // this waiter has already freed one reservation
}

type claimed struct {
	sess store.Session
	err  error
}

// lookahead bounds how far past the head the dispatcher looks in one round,
// so a waiter whose reuse key cannot be served (only other keys' reserved
// sandboxes are warm) does not block everyone behind it.
const lookahead = 8

func newClaimQueue(s *store.Store, pool string) *claimQueue {
	return &claimQueue{s: s, pool: pool, kick: make(chan struct{}, 1)}
}

// wake tells the dispatcher a sandbox may have become free.
func (q *claimQueue) wake() {
	select {
	case q.kick <- struct{}{}:
	default:
	}
}

// claim waits in line for a sandbox, until ctx ends or timeout passes.
func (q *claimQueue) claim(ctx context.Context, tenant, key string, ttl, timeout time.Duration) (store.Session, error) {
	w := &waiter{tenant: tenant, key: key, ttl: ttl, done: make(chan claimed, 1)}
	q.mu.Lock()
	q.waiters = append(q.waiters, w)
	if !q.running {
		q.running = true
		go q.dispatch()
	}
	q.mu.Unlock()
	q.wake()
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case c := <-w.done:
		return c.sess, c.err
	case <-ctx.Done():
	case <-t.C:
	}
	q.mu.Lock()
	w.gone = true
	q.mu.Unlock()
	// The dispatcher may have claimed for us just now: give it back.
	select {
	case c := <-w.done:
		if c.err == nil {
			_ = q.s.CloseSession(context.Background(), c.sess.ID, "", 0, 0)
		}
	default:
	}
	if ctx.Err() != nil {
		return store.Session{}, ctx.Err()
	}
	return store.Session{}, store.ErrNoSandbox
}

// maybeEvict frees one idle reuse-key reservation (of another key) for a
// waiter that found nothing, at most once per waiter, so the pool manager
// can replace it with a fresh sandbox. Attempts that find nothing to evict
// are throttled.
func (q *claimQueue) maybeEvict(ctx context.Context, w *waiter) {
	if w.evicted || time.Since(q.lastEvict) < 50*time.Millisecond {
		return
	}
	q.lastEvict = time.Now()
	if ok, err := q.s.EvictReservation(ctx, q.pool, w.key); err == nil && ok {
		w.evicted = true
		metrics.ReuseEvictions.Inc()
	}
}

func (q *claimQueue) dispatch() {
	ctx := context.Background()
	for {
		q.mu.Lock()
		live := q.waiters[:0]
		for _, w := range q.waiters {
			if !w.gone {
				live = append(live, w)
			}
		}
		q.waiters = live
		if len(q.waiters) == 0 {
			q.running = false
			q.mu.Unlock()
			return
		}
		n := len(q.waiters)
		if n > lookahead {
			n = lookahead
		}
		batch := append([]*waiter(nil), q.waiters[:n]...)
		q.mu.Unlock()

		// Once a waiter finds nothing, a waiter behind it who could only take
		// the same sandboxes must not be tried in this round: a sandbox freed
		// in between would go to it ahead of the earlier waiter. A failed key
		// K means no unreserved and no K-reserved sandbox was warm, so later
		// waiters with K or with no key are skipped; a failed unkeyed waiter
		// means no unreserved one, so later unkeyed waiters are skipped.
		served := 0
		failed := map[string]bool{}
		anyFailed := false
		for _, w := range batch {
			if failed[w.key] || (w.key == "" && anyFailed) {
				continue
			}
			sess, err := q.s.ClaimSession(ctx, newID("ses-"), w.tenant, q.pool, w.key, w.ttl)
			if errors.Is(err, store.ErrNoSandbox) {
				failed[w.key] = true
				anyFailed = true
				q.maybeEvict(ctx, w)
				continue
			}
			q.mu.Lock()
			for i, x := range q.waiters {
				if x == w {
					q.waiters = append(q.waiters[:i], q.waiters[i+1:]...)
					break
				}
			}
			q.mu.Unlock()
			w.done <- claimed{sess, err}
			served++
		}
		if served == 0 {
			select {
			case <-q.kick:
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
}
