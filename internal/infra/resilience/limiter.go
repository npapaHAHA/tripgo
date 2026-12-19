package resilience

import (
	"context"
	"errors"
	"sync"
	"time"
)

var ErrLimited = errors.New("push rate limit exceeded")

type Limiter struct {
	mu                  sync.Mutex
	tokens, burst, rate float64
	last                time.Time
	now                 func() time.Time
	metrics             metrics
}

func NewLimiter(rps float64, burst int, m metrics, now func() time.Time) *Limiter {
	return &Limiter{tokens: float64(burst), burst: float64(burst), rate: rps, last: now(), now: now, metrics: m}
}

func (l *Limiter) Allow(ctx context.Context) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	now := l.now()
	elapsed := max(0, now.Sub(l.last).Seconds())
	l.tokens = min(l.burst, l.tokens+elapsed*l.rate)
	l.last = now
	if l.tokens < 1 {
		l.metrics.Limit(ctx, "push", "throttled")
		return false
	}
	l.tokens--
	l.metrics.Limit(ctx, "push", "allowed")
	return true
}
