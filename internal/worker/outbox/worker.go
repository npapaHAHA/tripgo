package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/npapaHAHA/tripgo/internal/domain/event"
	"github.com/npapaHAHA/tripgo/internal/infra/resilience"
)

//go:generate go tool mockgen -source worker.go -destination mocks_test.go -package outbox_test
type repository interface {
	Pending(context.Context, int) ([]event.Outbox, error)
	Published(context.Context, uuid.UUID, time.Time) error
	Failed(context.Context, uuid.UUID, string, time.Time) error
	Stats(context.Context) (int64, time.Time, error)
}
type publisher interface {
	Send(context.Context, event.Outbox) error
}
type txManager interface {
	Do(context.Context, func(context.Context) error) error
}
type metrics interface {
	OutboxResult(context.Context, string)
	OutboxPending(context.Context, int64, time.Duration)
}
type Config struct {
	Interval, QueryTimeout, PublishTimeout time.Duration
	BatchSize                              int
}
type Worker struct {
	cfg       Config
	repo      repository
	tx        txManager
	publisher publisher
	retry     *resilience.Retry
	metrics   metrics
	logger    *slog.Logger
	now       func() time.Time
	cancel    context.CancelFunc
	done      chan struct{}
}

func New(cfg Config, repo repository, tx txManager, p publisher, retry *resilience.Retry, m metrics, logger *slog.Logger, now func() time.Time) *Worker {
	return &Worker{cfg: cfg, repo: repo, tx: tx, publisher: p, retry: retry, metrics: m, logger: logger, now: now, done: make(chan struct{})}
}

func (w *Worker) Start(ctx context.Context) {
	ctx, w.cancel = context.WithCancel(ctx)
	go func() {
		defer close(w.done)
		ticker := time.NewTicker(w.cfg.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := w.ProcessBatch(ctx); err != nil && ctx.Err() == nil {
					w.logger.ErrorContext(ctx, "publish outbox batch failed", "error", err)
				}
			}
		}
	}()
}

func (w *Worker) Shutdown(ctx context.Context) error {
	if w.cancel == nil {
		return nil
	}
	w.cancel()
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *Worker) ProcessBatch(ctx context.Context) error {
	batchCtx, cancel := context.WithTimeout(ctx, 2*w.cfg.QueryTimeout+time.Duration(w.cfg.BatchSize)*w.cfg.PublishTimeout)
	defer cancel()
	err := w.tx.Do(batchCtx, func(txCtx context.Context) error {
		queryCtx, cancelQuery := context.WithTimeout(txCtx, w.cfg.QueryTimeout)
		events, err := w.repo.Pending(queryCtx, w.cfg.BatchSize)
		cancelQuery()
		if err != nil {
			return err
		}
		for _, e := range events {
			publishCtx, cancelPublish := context.WithTimeout(txCtx, w.cfg.PublishTimeout)
			publishErr := w.publisher.Send(publishCtx, e)
			cancelPublish()
			result := "ok"
			if publishErr != nil {
				result = "error"
			}
			w.metrics.OutboxResult(txCtx, result)
			updateCtx, cancelUpdate := context.WithTimeout(txCtx, w.cfg.QueryTimeout)
			if publishErr == nil {
				err = w.repo.Published(updateCtx, e.ID, w.now().UTC())
			} else {
				err = w.repo.Failed(updateCtx, e.ID, publishErr.Error(), w.now().UTC().Add(w.retry.Delay(e.Attempts+1)))
				w.logger.WarnContext(txCtx, "outbox event postponed", "event_id", e.ID, "error", publishErr)
			}
			cancelUpdate()
			if err != nil {
				return fmt.Errorf("update outbox: %w", err)
			}
		}
		return nil
	})
	statsCtx, cancelStats := context.WithTimeout(ctx, w.cfg.QueryTimeout)
	defer cancelStats()
	count, oldest, statsErr := w.repo.Stats(statsCtx)
	if statsErr == nil {
		age := time.Duration(0)
		if count > 0 {
			age = max(0, w.now().Sub(oldest))
		}
		w.metrics.OutboxPending(ctx, count, age)
	}
	return errors.Join(err, statsErr)
}
