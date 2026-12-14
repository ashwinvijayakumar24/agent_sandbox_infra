package llm

import (
	"context"
	"math"
	"sync"
	"time"
)

// Limiter is a pair of token buckets, one counting requests and one counting
// model tokens (prompt plus completion). One Limiter is shared by every task
// a worker process runs, so the whole worker stays under the gateway's rate
// limits however many episodes run at once.
//
// A request reserves an estimate of its tokens before it is sent and
// settles the difference with Settle once the real usage is known, so the
// bucket can go into debt; later requests then wait for it to refill.
type Limiter struct {
	mu        sync.Mutex
	reqRate   float64 // requests per second; 0 means unlimited
	tokRate   float64 // tokens per second; 0 means unlimited
	reqBurst  float64
	tokBurst  float64
	reqAvail  float64
	tokAvail  float64
	last      time.Time
	now       func() time.Time
	waitTotal time.Duration
}

// NewLimiter returns a limiter allowing rps requests and tps tokens per
// second, each with one second of burst. Zero disables that bucket.
func NewLimiter(rps, tps float64) *Limiter {
	l := &Limiter{reqRate: rps, tokRate: tps, now: time.Now}
	l.reqBurst = math.Max(rps, 1)
	l.tokBurst = math.Max(tps, 1)
	l.reqAvail, l.tokAvail = l.reqBurst, l.tokBurst
	l.last = l.now()
	return l
}

func (l *Limiter) refill() {
	t := l.now()
	dt := t.Sub(l.last).Seconds()
	l.last = t
	if dt <= 0 {
		return
	}
	l.reqAvail = math.Min(l.reqBurst, l.reqAvail+dt*l.reqRate)
	l.tokAvail = math.Min(l.tokBurst, l.tokAvail+dt*l.tokRate)
}

// Wait blocks until one request carrying about tokens tokens may be sent,
// then takes them from the buckets. A request larger than the token burst
// waits for a full bucket and then drives it negative.
func (l *Limiter) Wait(ctx context.Context, tokens float64) error {
	if l == nil {
		return nil
	}
	start := time.Now()
	defer func() {
		l.mu.Lock()
		l.waitTotal += time.Since(start)
		l.mu.Unlock()
	}()
	for {
		l.mu.Lock()
		l.refill()
		needTok := math.Min(tokens, l.tokBurst)
		reqOK := l.reqRate <= 0 || l.reqAvail >= 1
		tokOK := l.tokRate <= 0 || l.tokAvail >= needTok
		if reqOK && tokOK {
			if l.reqRate > 0 {
				l.reqAvail--
			}
			if l.tokRate > 0 {
				l.tokAvail -= tokens
			}
			l.mu.Unlock()
			return nil
		}
		var wait float64
		if !reqOK {
			wait = (1 - l.reqAvail) / l.reqRate
		}
		if !tokOK {
			wait = math.Max(wait, (needTok-l.tokAvail)/l.tokRate)
		}
		l.mu.Unlock()
		d := time.Duration(wait*float64(time.Second)) + time.Millisecond
		t := time.NewTimer(d)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

// Settle charges (delta > 0) or refunds (delta < 0) tokens after the real
// usage of a request is known.
func (l *Limiter) Settle(delta float64) {
	if l == nil || l.tokRate <= 0 {
		return
	}
	l.mu.Lock()
	l.refill()
	l.tokAvail = math.Min(l.tokBurst, l.tokAvail-delta)
	l.mu.Unlock()
}

// Waited is the total time callers spent blocked in Wait.
func (l *Limiter) Waited() time.Duration {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.waitTotal
}
