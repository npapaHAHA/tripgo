package finish

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
)

//go:generate go tool mockgen -source publish.go -destination publish_mocks_test.go -package finish_test
type finisher interface {
	Execute(context.Context, uuid.UUID) (trip.Trip, error)
}
type publisher interface {
	Completed(context.Context, trip.Trip) error
}
type (
	eventMetrics interface{ EventPublished(context.Context, string) }
	Publishing   struct {
		next      finisher
		publisher publisher
		metrics   eventMetrics
		logger    *slog.Logger
		timeout   time.Duration
	}
)

func WithPublisher(next finisher, publisher publisher, metrics eventMetrics, logger *slog.Logger, timeout time.Duration) *Publishing {
	return &Publishing{next: next, publisher: publisher, metrics: metrics, logger: logger, timeout: timeout}
}

func (p *Publishing) Execute(ctx context.Context, id uuid.UUID) (trip.Trip, error) {
	value, err := p.next.Execute(ctx, id)
	if err != nil {
		return trip.Trip{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	result := "ok"
	if err := p.publisher.Completed(ctx, value); err != nil {
		result = "error"
		p.logger.ErrorContext(ctx, "publish completed trip failed", "error", err)
	}
	p.metrics.EventPublished(ctx, result)
	return value, nil
}
