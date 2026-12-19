package outbox_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	"github.com/npapaHAHA/tripgo/internal/domain/event"
	"github.com/npapaHAHA/tripgo/internal/infra/resilience"
	"github.com/npapaHAHA/tripgo/internal/worker/outbox"
)

type transaction struct{}

func (transaction) Do(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
func TestMain(m *testing.M)                                                      { goleak.VerifyTestMain(m) }

func TestProcessBatch(t *testing.T) {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	outgoing := event.Outbox{ID: uuid.MustParse("00000000-0000-4000-8000-000000000001"), CreatedAt: at.Add(-time.Second)}
	failure := errors.New("broker unavailable")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := outbox.Config{Interval: time.Second, QueryTimeout: time.Second, PublishTimeout: time.Second, BatchSize: 10}
	retry := resilience.NewRetry(resilience.RetryConfig{MaxAttempts: 1, Initial: 100 * time.Millisecond, Max: time.Second, Multiplier: 2}, nil)
	tests := []struct {
		name  string
		setup func(*gomock.Controller) *outbox.Worker
	}{
		{name: "published", setup: func(ctrl *gomock.Controller) *outbox.Worker {
			repo, publisher, metrics := NewMockrepository(ctrl), NewMockpublisher(ctrl), NewMockmetrics(ctrl)
			gomock.InOrder(
				repo.EXPECT().Pending(gomock.Any(), 10).Return([]event.Outbox{outgoing}, nil),
				publisher.EXPECT().Send(gomock.Any(), outgoing).Return(nil),
				metrics.EXPECT().OutboxResult(gomock.Any(), "ok"),
				repo.EXPECT().Published(gomock.Any(), outgoing.ID, at).Return(nil),
				repo.EXPECT().Stats(gomock.Any()).Return(int64(0), at, nil),
				metrics.EXPECT().OutboxPending(gomock.Any(), int64(0), time.Duration(0)),
			)
			return outbox.New(cfg, repo, transaction{}, publisher, retry, metrics, logger, func() time.Time { return at })
		}},
		{name: "broker failure is postponed", setup: func(ctrl *gomock.Controller) *outbox.Worker {
			repo, publisher, metrics := NewMockrepository(ctrl), NewMockpublisher(ctrl), NewMockmetrics(ctrl)
			gomock.InOrder(
				repo.EXPECT().Pending(gomock.Any(), 10).Return([]event.Outbox{outgoing}, nil),
				publisher.EXPECT().Send(gomock.Any(), outgoing).Return(failure),
				metrics.EXPECT().OutboxResult(gomock.Any(), "error"),
				repo.EXPECT().Failed(gomock.Any(), outgoing.ID, failure.Error(), at.Add(100*time.Millisecond)).Return(nil),
				repo.EXPECT().Stats(gomock.Any()).Return(int64(1), outgoing.CreatedAt, nil),
				metrics.EXPECT().OutboxPending(gomock.Any(), int64(1), time.Second),
			)
			return outbox.New(cfg, repo, transaction{}, publisher, retry, metrics, logger, func() time.Time { return at })
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, tt.setup(gomock.NewController(t)).ProcessBatch(context.Background()))
		})
	}
}

func TestShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl := gomock.NewController(t)
		worker := outbox.New(outbox.Config{Interval: time.Hour}, NewMockrepository(ctrl), transaction{}, NewMockpublisher(ctrl), nil, NewMockmetrics(ctrl), slog.New(slog.NewTextHandler(io.Discard, nil)), time.Now)
		worker.Start(context.Background())
		require.NoError(t, worker.Shutdown(context.Background()))
	})
}
