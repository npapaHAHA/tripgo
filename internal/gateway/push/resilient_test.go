package push_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/npapaHAHA/tripgo/internal/gateway/push"
	"github.com/npapaHAHA/tripgo/internal/infra/resilience"
)

func TestResilientPush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl := gomock.NewController(t)
		gateway := NewMockgateway(ctrl)
		metrics := NewMockmetrics(ctrl)
		id := uuid.MustParse("00000000-0000-4000-8000-000000000001")
		retry := resilience.NewRetry(resilience.RetryConfig{MaxAttempts: 3, Initial: time.Millisecond, Max: time.Second, Multiplier: 2}, metrics)
		limiter := resilience.NewLimiter(10, 10, metrics, time.Now)
		breaker := resilience.NewBreaker(resilience.BreakerConfig{Failures: 2, Successes: 1, OpenTimeout: time.Second}, metrics, time.Now)
		gomock.InOrder(
			metrics.EXPECT().Limit(gomock.Any(), "push", "allowed"),
			gateway.EXPECT().RequestPosition(gomock.Any(), id, id).Return(status.Error(codes.Unavailable, "down")),
			metrics.EXPECT().Retry(gomock.Any(), "push", "retry"),
			metrics.EXPECT().Limit(gomock.Any(), "push", "allowed"),
			gateway.EXPECT().RequestPosition(gomock.Any(), id, id).Return(nil),
			metrics.EXPECT().Retry(gomock.Any(), "push", "success"),
		)
		client := push.WithResilience(gateway, retry, limiter, breaker, time.Second)
		require.NoError(t, client.RequestPosition(context.Background(), id, id))
	})
}

func TestOpenCircuitSkipsNetwork(t *testing.T) {
	ctrl := gomock.NewController(t)
	gateway := NewMockgateway(ctrl)
	metrics := NewMockmetrics(ctrl)
	id := uuid.New()
	retry := resilience.NewRetry(resilience.RetryConfig{MaxAttempts: 1}, metrics)
	limiter := resilience.NewLimiter(10, 10, metrics, time.Now)
	breaker := resilience.NewBreaker(resilience.BreakerConfig{Failures: 1, Successes: 1, OpenTimeout: time.Hour}, metrics, time.Now)
	gomock.InOrder(
		metrics.EXPECT().Limit(gomock.Any(), "push", "allowed"),
		gateway.EXPECT().RequestPosition(gomock.Any(), id, id).Return(status.Error(codes.Unavailable, "down")),
		metrics.EXPECT().Retry(gomock.Any(), "push", "exhausted"),
		metrics.EXPECT().BreakerState(gomock.Any(), "open"),
	)
	client := push.WithResilience(gateway, retry, limiter, breaker, time.Second)
	require.Error(t, client.RequestPosition(context.Background(), id, id))
	require.ErrorIs(t, client.RequestPosition(context.Background(), id, id), resilience.ErrOpen)
}

func TestTaskBudgetIncludesAllAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl := gomock.NewController(t)
		gateway := NewMockgateway(ctrl)
		metrics := NewMockmetrics(ctrl)
		id := uuid.New()
		retry := resilience.NewRetry(resilience.RetryConfig{MaxAttempts: 3, Initial: time.Millisecond, Max: time.Second, Multiplier: 2}, metrics)
		limiter := resilience.NewLimiter(10, 10, metrics, time.Now)
		breaker := resilience.NewBreaker(resilience.BreakerConfig{Failures: 2, Successes: 1, OpenTimeout: time.Second}, metrics, time.Now)
		gomock.InOrder(
			metrics.EXPECT().Limit(gomock.Any(), "push", "allowed"),
			gateway.EXPECT().RequestPosition(gomock.Any(), id, id).Do(func(ctx context.Context, _, _ uuid.UUID) { <-ctx.Done() }).Return(context.DeadlineExceeded),
			metrics.EXPECT().Retry(gomock.Any(), "push", "exhausted"),
		)
		client := push.WithResilience(gateway, retry, limiter, breaker, time.Second)
		started := time.Now()
		require.ErrorIs(t, client.RequestPosition(context.Background(), id, id), context.DeadlineExceeded)
		require.Equal(t, time.Second, time.Since(started))
	})
}

func TestRateLimitSkipsNetwork(t *testing.T) {
	ctrl := gomock.NewController(t)
	gateway := NewMockgateway(ctrl)
	metrics := NewMockmetrics(ctrl)
	id := uuid.New()
	retry := resilience.NewRetry(resilience.RetryConfig{MaxAttempts: 3}, metrics)
	now := time.Now()
	limiter := resilience.NewLimiter(10, 1, metrics, func() time.Time { return now })
	breaker := resilience.NewBreaker(resilience.BreakerConfig{Failures: 2, Successes: 1, OpenTimeout: time.Second}, metrics, time.Now)
	gomock.InOrder(metrics.EXPECT().Limit(gomock.Any(), "push", "allowed"), metrics.EXPECT().Limit(gomock.Any(), "push", "throttled"))
	require.True(t, limiter.Allow(context.Background()))
	client := push.WithResilience(gateway, retry, limiter, breaker, time.Second)
	require.ErrorIs(t, client.RequestPosition(context.Background(), id, id), resilience.ErrLimited)
}
