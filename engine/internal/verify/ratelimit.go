package verify

import (
	"context"
	"sync"
	"time"
)

// qpsLimiter is a simple token-bucket rate limiter used to cap DNS lookups at
// a configurable queries-per-second rate (PRD §7.5: ≤ 10 QPS).
type qpsLimiter struct {
	mu     sync.Mutex
	rate   float64 // tokens added per second
	burst  float64 // bucket capacity
	tokens float64
	last   time.Time
}

func newQPSLimiter(qps float64) *qpsLimiter {
	// Allow a small burst equal to the per-second rate so short bursts of
	// lookups are not serialized one-by-one.
	return &qpsLimiter{
		rate:   qps,
		burst:  qps,
		tokens: qps,
		last:   time.Now(),
	}
}

// Wait blocks until a token is available or ctx is done. It is safe for
// concurrent use.
func (l *qpsLimiter) Wait(ctx context.Context) error {
	for {
		l.mu.Lock()
		l.refill()
		if l.tokens >= 1 {
			l.tokens--
			l.mu.Unlock()
			return nil
		}
		// Compute how long until one token is available.
		need := 1 - l.tokens
		wait := time.Duration(need / l.rate * float64(time.Second))
		l.mu.Unlock()

		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
			// Another goroutine may have taken the token we waited for;
			// loop and try again rather than returning success.
		}
	}
}

func (l *qpsLimiter) refill() {
	now := time.Now()
	elapsed := now.Sub(l.last).Seconds()
	if elapsed <= 0 {
		return
	}
	l.tokens += elapsed * l.rate
	if l.tokens > l.burst {
		l.tokens = l.burst
	}
	l.last = now
}
