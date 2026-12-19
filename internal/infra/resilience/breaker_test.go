package resilience

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestBreakerRecovery(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := NewMockmetrics(gomock.NewController(t))
	gomock.InOrder(
		m.EXPECT().BreakerState(ctx, "open"),
		m.EXPECT().BreakerState(ctx, "half-open"),
		m.EXPECT().BreakerState(ctx, "closed"),
	)
	b := NewBreaker(BreakerConfig{Failures: 2, Successes: 2, OpenTimeout: time.Second}, m, func() time.Time { return now })
	for range 2 {
		done, err := b.Acquire(ctx)
		require.NoError(t, err)
		done(status.Error(codes.Unavailable, "down"))
	}
	_, err := b.Acquire(ctx)
	require.ErrorIs(t, err, ErrOpen)
	now = now.Add(time.Second)
	probe, err := b.Acquire(ctx)
	require.NoError(t, err)
	_, err = b.Acquire(ctx)
	require.ErrorIs(t, err, ErrOpen)
	probe(nil)
	probe, err = b.Acquire(ctx)
	require.NoError(t, err)
	probe(nil)
	require.Equal(t, "closed", b.state)
}

func TestFailedProbeReopensBreaker(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := NewMockmetrics(gomock.NewController(t))
	gomock.InOrder(
		m.EXPECT().BreakerState(ctx, "open"),
		m.EXPECT().BreakerState(ctx, "half-open"),
		m.EXPECT().BreakerState(ctx, "open"),
	)
	b := NewBreaker(BreakerConfig{Failures: 1, Successes: 1, OpenTimeout: time.Second}, m, func() time.Time { return now })
	done, err := b.Acquire(ctx)
	require.NoError(t, err)
	done(status.Error(codes.Unavailable, "down"))
	now = now.Add(time.Second)
	done, err = b.Acquire(ctx)
	require.NoError(t, err)
	done(status.Error(codes.Unavailable, "still down"))
	_, err = b.Acquire(ctx)
	require.ErrorIs(t, err, ErrOpen)
}

func TestOldCompletionCannotCloseNewCircuit(t *testing.T) {
	ctx := context.Background()
	m := NewMockmetrics(gomock.NewController(t))
	m.EXPECT().BreakerState(ctx, "open")
	b := NewBreaker(BreakerConfig{Failures: 1, Successes: 1, OpenTimeout: time.Second}, m, time.Now)
	old, err := b.Acquire(ctx)
	require.NoError(t, err)
	failed, err := b.Acquire(ctx)
	require.NoError(t, err)
	failed(status.Error(codes.Unavailable, "down"))
	old(nil)
	_, err = b.Acquire(ctx)
	require.ErrorIs(t, err, ErrOpen)
}

func TestConcurrentBreaker(t *testing.T) {
	ctx := context.Background()
	m := NewMockmetrics(gomock.NewController(t))
	m.EXPECT().BreakerState(ctx, "open")
	b := NewBreaker(BreakerConfig{Failures: 2, Successes: 1, OpenTimeout: time.Hour}, m, time.Now)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			<-start
			done, err := b.Acquire(ctx)
			if err == nil {
				done(status.Error(codes.Unavailable, "down"))
			}
		})
	}
	close(start)
	wg.Wait()
	_, err := b.Acquire(ctx)
	require.ErrorIs(t, err, ErrOpen)
}

func TestCanceledProbeDoesNotCloseBreaker(t *testing.T) {
	ctx := t.Context()
	now := time.Now()
	m := NewMockmetrics(gomock.NewController(t))
	gomock.InOrder(
		m.EXPECT().BreakerState(ctx, "open"),
		m.EXPECT().BreakerState(ctx, "half-open"),
	)
	b := NewBreaker(BreakerConfig{Failures: 1, Successes: 1, OpenTimeout: time.Second}, m, func() time.Time { return now })
	done, err := b.Acquire(ctx)
	require.NoError(t, err)
	done(status.Error(codes.Unavailable, "down"))
	now = now.Add(time.Second)
	probe, err := b.Acquire(ctx)
	require.NoError(t, err)
	probe(status.Error(codes.Canceled, "canceled"))
	require.Equal(t, halfOpen, b.state)
}
