package resilience

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func retryConfig() RetryConfig {
	return RetryConfig{MaxAttempts: 3, Initial: 100 * time.Millisecond, Max: 400 * time.Millisecond, Multiplier: 2}
}

func TestBackoff(t *testing.T) {
	r := NewRetry(retryConfig(), nil)
	for i, want := range []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 400 * time.Millisecond} {
		require.Equal(t, want, r.Delay(i+1))
	}
	r.cfg.Jitter = 0.2
	for _, random := range []float64{0, 0.5, 1} {
		r.random = func() float64 { return random }
		for attempt := 1; attempt <= 5; attempt++ {
			base := min(400*time.Millisecond, 100*time.Millisecond*time.Duration(1<<(attempt-1)))
			delay := r.Delay(attempt)
			require.GreaterOrEqual(t, delay, time.Duration(float64(base)*0.8))
			require.LessOrEqual(t, delay, min(400*time.Millisecond, time.Duration(float64(base)*1.2)))
		}
	}
}

func TestRetry(t *testing.T) {
	temporary := status.Error(codes.Unavailable, "unavailable")
	permanent := status.Error(codes.InvalidArgument, "bad request")
	tests := []struct {
		name       string
		errors     []error
		setup      func(*gomock.Controller) *Retry
		wantErr    error
		wantDelays []time.Duration
	}{
		{name: "success after retries", errors: []error{temporary, temporary, nil}, wantDelays: []time.Duration{100 * time.Millisecond, 200 * time.Millisecond}, setup: func(ctrl *gomock.Controller) *Retry {
			m := NewMockmetrics(ctrl)
			gomock.InOrder(
				m.EXPECT().Retry(gomock.Any(), "push", "retry"),
				m.EXPECT().Retry(gomock.Any(), "push", "retry"),
				m.EXPECT().Retry(gomock.Any(), "push", "success"),
			)
			return NewRetry(retryConfig(), m)
		}},
		{name: "attempts exhausted", errors: []error{temporary, temporary, temporary}, wantErr: temporary, wantDelays: []time.Duration{100 * time.Millisecond, 200 * time.Millisecond}, setup: func(ctrl *gomock.Controller) *Retry {
			m := NewMockmetrics(ctrl)
			gomock.InOrder(
				m.EXPECT().Retry(gomock.Any(), "push", "retry"),
				m.EXPECT().Retry(gomock.Any(), "push", "retry"),
				m.EXPECT().Retry(gomock.Any(), "push", "exhausted"),
			)
			return NewRetry(retryConfig(), m)
		}},
		{name: "invalid argument is not retried", errors: []error{permanent}, wantErr: permanent, setup: func(ctrl *gomock.Controller) *Retry { return NewRetry(retryConfig(), NewMockmetrics(ctrl)) }},
		{name: "retry after overrides backoff", errors: []error{&AfterError{Err: status.Error(codes.ResourceExhausted, "limited"), Delay: 300 * time.Millisecond}, nil}, wantDelays: []time.Duration{300 * time.Millisecond}, setup: func(ctrl *gomock.Controller) *Retry {
			m := NewMockmetrics(ctrl)
			gomock.InOrder(
				m.EXPECT().Retry(gomock.Any(), "push", "retry"),
				m.EXPECT().Retry(gomock.Any(), "push", "success"),
			)
			return NewRetry(retryConfig(), m)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := tt.setup(gomock.NewController(t))
			var delays []time.Duration
			r.wait = func(_ context.Context, d time.Duration) error { delays = append(delays, d); return nil }
			calls := 0
			err := r.Do(context.Background(), "push", func(context.Context) error {
				require.Less(t, calls, len(tt.errors))
				err := tt.errors[calls]
				calls++
				return err
			})
			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, len(tt.errors), calls)
			require.Equal(t, tt.wantDelays, delays)
		})
	}
}

func TestRetryCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		m := NewMockmetrics(gomock.NewController(t))
		m.EXPECT().Retry(gomock.Any(), "push", "retry")
		r := NewRetry(retryConfig(), m)
		done := make(chan error, 1)
		go func() {
			done <- r.Do(ctx, "push", func(context.Context) error { return status.Error(codes.Unavailable, "down") })
		}()
		synctest.Wait()
		cancel()
		require.ErrorIs(t, <-done, context.Canceled)
	})
}

func TestRetryAfterDoesNotFitBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		m := NewMockmetrics(gomock.NewController(t))
		m.EXPECT().Retry(gomock.Any(), "push", "exhausted")
		r := NewRetry(retryConfig(), m)
		calls := 0
		err := r.Do(ctx, "push", func(context.Context) error {
			calls++
			return &AfterError{Err: status.Error(codes.ResourceExhausted, "limited"), Delay: 2 * time.Second}
		})
		require.Error(t, err)
		require.Equal(t, 1, calls)
		require.NoError(t, ctx.Err())
	})
}

func TestRetryable(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want bool
	}{
		{"timeout", context.DeadlineExceeded, true},
		{"cancelled", context.Canceled, false},
		{"http 400", &httpStatusError{Code: 400}, false},
		{"http 429", &httpStatusError{Code: 429}, true},
		{"http 503", &httpStatusError{Code: 503}, true},
		{"grpc unavailable", status.Error(codes.Unavailable, "down"), true},
		{"grpc invalid", status.Error(codes.InvalidArgument, "bad"), false},
		{"kafka timeout", kgo.ErrRecordTimeout, true},
		{"kafka retries", kgo.ErrRecordRetries, true},
		{"kafka invalid topic", kerr.InvalidTopicException, false},
		{"other", errors.New("bad config"), false},
	} {
		t.Run(tt.name, func(t *testing.T) { require.Equal(t, tt.want, Retryable(tt.err)) })
	}
}

func TestRetryAfterHeader(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		header string
		want   time.Duration
		valid  bool
	}{{"2", 2 * time.Second, true}, {"0", 0, true}, {now.Add(3 * time.Second).Format(http.TimeFormat), 3 * time.Second, true}, {"broken", 0, false}, {"-1", 0, false}} {
		delay, ok := RetryAfter(tt.header, now)
		require.Equal(t, tt.valid, ok)
		require.Equal(t, tt.want, delay)
	}
}

type httpStatusError struct{ Code int }

func (e *httpStatusError) HTTPStatus() int { return e.Code }
func (e *httpStatusError) Error() string   { return fmt.Sprintf("HTTP %d", e.Code) }
