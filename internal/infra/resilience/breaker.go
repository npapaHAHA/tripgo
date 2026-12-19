package resilience

import (
	"context"
	"errors"
	"sync"
	"time"
)

const halfOpen = "half-open"

var ErrOpen = errors.New("push circuit is open")

type BreakerConfig struct {
	Failures, Successes int
	OpenTimeout         time.Duration
}
type Breaker struct {
	mu                  sync.Mutex
	cfg                 BreakerConfig
	state               string
	failures, successes int
	generation          uint64
	opened              time.Time
	probe               bool
	now                 func() time.Time
	metrics             metrics
}

func NewBreaker(cfg BreakerConfig, m metrics, now func() time.Time) *Breaker {
	return &Breaker{cfg: cfg, state: "closed", now: now, metrics: m}
}

func (b *Breaker) transition(ctx context.Context, state string) {
	b.state = state
	b.generation++
	b.failures = 0
	b.successes = 0
	b.probe = false
	if state == "open" {
		b.opened = b.now()
	}
	b.metrics.BreakerState(ctx, state)
}

func (b *Breaker) Acquire(ctx context.Context) (func(error), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == "open" {
		if b.now().Sub(b.opened) < b.cfg.OpenTimeout {
			return nil, ErrOpen
		}
		b.transition(ctx, halfOpen)
	}
	if b.state == halfOpen {
		if b.probe {
			return nil, ErrOpen
		}
		b.probe = true
	}
	generation := b.generation
	return func(err error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if generation != b.generation {
			return
		}
		b.probe = false
		if errors.Is(err, ErrLimited) || errors.Is(err, context.Canceled) {
			return
		}
		if Retryable(err) {
			b.failures++
			if b.state == halfOpen || b.failures >= b.cfg.Failures {
				b.transition(ctx, "open")
			}
			return
		}
		b.failures = 0
		if b.state == halfOpen {
			b.successes++
			if b.successes >= b.cfg.Successes {
				b.transition(ctx, "closed")
			}
		}
	}, nil
}
