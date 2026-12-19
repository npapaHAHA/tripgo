package resilience

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

//go:generate go tool mockgen -source retry.go -destination mocks_test.go -package resilience
type metrics interface {
	Retry(context.Context, string, string)
	Limit(context.Context, string, string)
	BreakerState(context.Context, string)
}
type RetryConfig struct {
	MaxAttempts        int
	Initial, Max       time.Duration
	Multiplier, Jitter float64
}
type Retry struct {
	cfg     RetryConfig
	metrics metrics
	wait    func(context.Context, time.Duration) error
	random  func() float64
	now     func() time.Time
}

func NewRetry(cfg RetryConfig, m metrics) *Retry {
	return &Retry{cfg: cfg, metrics: m, wait: Wait, random: rand.Float64, now: time.Now}
}

func Wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (r *Retry) Delay(attempt int) time.Duration {
	base := min(float64(r.cfg.Max), float64(r.cfg.Initial)*math.Pow(r.cfg.Multiplier, float64(max(0, attempt-1))))
	return time.Duration(min(float64(r.cfg.Max), base*(1+r.cfg.Jitter*(2*r.random()-1))))
}

func (r *Retry) Do(ctx context.Context, operation string, fn func(context.Context) error) error {
	for attempt := 1; attempt <= r.cfg.MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := fn(ctx)
		if err == nil {
			r.metrics.Retry(ctx, operation, "success")
			return nil
		}
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				r.metrics.Retry(ctx, operation, "exhausted")
			}
			return ctx.Err()
		}
		if !Retryable(err) {
			return err
		}
		if attempt == r.cfg.MaxAttempts {
			r.metrics.Retry(ctx, operation, "exhausted")
			return err
		}
		delay := r.Delay(attempt)
		var after *AfterError
		if errors.As(err, &after) {
			delay = after.Delay
		}
		if deadline, ok := ctx.Deadline(); ok && deadline.Sub(r.now()) <= delay {
			r.metrics.Retry(ctx, operation, "exhausted")
			return err
		}
		r.metrics.Retry(ctx, operation, "retry")
		if err := r.wait(ctx, delay); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				r.metrics.Retry(ctx, operation, "exhausted")
			}
			return err
		}
	}
	return fmt.Errorf("retry requires a positive attempt limit")
}

type AfterError struct {
	Err   error
	Delay time.Duration
}

func (e *AfterError) Error() string { return e.Err.Error() }
func (e *AfterError) Unwrap() error { return e.Err }
func RetryAfter(header string, now time.Time) (time.Duration, bool) {
	if seconds, err := strconv.ParseInt(header, 10, 64); err == nil && seconds >= 0 && seconds <= int64(math.MaxInt64)/int64(time.Second) {
		return time.Duration(seconds) * time.Second, true
	}
	if at, err := http.ParseTime(header); err == nil {
		return max(0, at.Sub(now)), true
	}
	return 0, false
}

func Retryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, kgo.ErrRecordTimeout) || errors.Is(err, kgo.ErrRecordRetries) {
		return true
	}
	var httpErr interface{ HTTPStatus() int }
	if errors.As(err, &httpErr) {
		code := httpErr.HTTPStatus()
		return code == 429 || code >= 500 && code <= 599
	}
	switch status.Code(err) {
	case codes.Unavailable, codes.ResourceExhausted, codes.DeadlineExceeded:
		return true
	}
	var network net.Error
	return errors.As(err, &network) || kerr.IsRetriable(err)
}
