package push

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/npapaHAHA/tripgo/internal/infra/resilience"
)

//go:generate go tool mockgen -source ../../infra/resilience/retry.go -destination resilience_mocks_test.go -package push_test
//go:generate go tool mockgen -source resilient.go -destination resilient_mocks_test.go -package push_test
type gateway interface {
	RequestPosition(context.Context, uuid.UUID, uuid.UUID) error
}
type Resilient struct {
	next    gateway
	retry   *resilience.Retry
	limiter *resilience.Limiter
	breaker *resilience.Breaker
	timeout time.Duration
}

func WithResilience(next gateway, retry *resilience.Retry, limiter *resilience.Limiter, breaker *resilience.Breaker, timeout time.Duration) *Resilient {
	return &Resilient{next: next, retry: retry, limiter: limiter, breaker: breaker, timeout: timeout}
}

func (c *Resilient) RequestPosition(ctx context.Context, tripID, driverID uuid.UUID) (err error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	ctx = context.WithValue(ctx, requestIDKey{}, uuid.NewString())
	if err := ctx.Err(); err != nil {
		return err
	}
	done, err := c.breaker.Acquire(ctx)
	if err != nil {
		return err
	}
	defer func() { done(err) }()
	return c.retry.Do(ctx, "push", func(ctx context.Context) error {
		if !c.limiter.Allow(ctx) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return resilience.ErrLimited
		}
		return c.next.RequestPosition(ctx, tripID, driverID)
	})
}
