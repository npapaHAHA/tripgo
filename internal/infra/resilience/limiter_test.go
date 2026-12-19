package resilience

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestLimiterRefill(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := NewMockmetrics(gomock.NewController(t))
	gomock.InOrder(
		m.EXPECT().Limit(ctx, "push", "allowed"),
		m.EXPECT().Limit(ctx, "push", "throttled"),
		m.EXPECT().Limit(ctx, "push", "allowed"),
	)
	limiter := NewLimiter(2, 1, m, func() time.Time { return now })
	require.True(t, limiter.Allow(ctx))
	now = now.Add(250 * time.Millisecond)
	require.False(t, limiter.Allow(ctx))
	now = now.Add(250 * time.Millisecond)
	require.True(t, limiter.Allow(ctx))
}

func TestLimiterRateAndBurst(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := NewMockmetrics(gomock.NewController(t))
	m.EXPECT().Limit(ctx, "push", "allowed").Times(13)
	m.EXPECT().Limit(ctx, "push", "throttled").Times(11)
	limiter := NewLimiter(10, 3, m, func() time.Time { return now })
	for range 3 {
		require.True(t, limiter.Allow(ctx))
	}
	require.False(t, limiter.Allow(ctx))
	for range 10 {
		now = now.Add(100 * time.Millisecond)
		require.True(t, limiter.Allow(ctx))
		require.False(t, limiter.Allow(ctx))
	}
}

func TestConcurrentLimiter(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := NewMockmetrics(gomock.NewController(t))
	m.EXPECT().Limit(ctx, "push", "allowed").Times(10)
	m.EXPECT().Limit(ctx, "push", "throttled").Times(90)
	limiter := NewLimiter(10, 10, m, func() time.Time { return now })
	start := make(chan struct{})
	var wg sync.WaitGroup
	var allowed atomic.Int64
	for range 100 {
		wg.Go(func() {
			<-start
			if limiter.Allow(ctx) {
				allowed.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	require.EqualValues(t, 10, allowed.Load())
}
