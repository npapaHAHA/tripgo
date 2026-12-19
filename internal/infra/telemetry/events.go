package telemetry

import (
	"context"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type eventMetrics struct {
	published, consumed metric.Int64Counter
	lag                 atomic.Int64
	duration            metric.Float64Histogram
}

func newEventMetrics(m metric.Meter) (*eventMetrics, error) {
	p, err := m.Int64Counter("tripgo.events.published")
	if err != nil {
		return nil, err
	}
	c, err := m.Int64Counter("tripgo.commands.consumed")
	if err != nil {
		return nil, err
	}
	g, err := m.Int64ObservableGauge("tripgo.consumer.lag")
	if err != nil {
		return nil, err
	}
	duration, err := m.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	v := &eventMetrics{published: p, consumed: c, duration: duration}
	_, err = m.RegisterCallback(func(_ context.Context, o metric.Observer) error { o.ObserveInt64(g, v.lag.Load()); return nil }, g)
	return v, err
}

func (m *eventMetrics) EventPublished(ctx context.Context, result string) {
	m.published.Add(ctx, 1, metric.WithAttributes(attribute.String("event_type", "trip.completed"), attribute.String("result", result)))
}

func (m *eventMetrics) CommandConsumed(ctx context.Context, result string) {
	m.consumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}
func (m *eventMetrics) ConsumerLag(lag int64) { m.lag.Store(lag) }

func (m *eventMetrics) PublishDuration(ctx context.Context, topic string, elapsed time.Duration) {
	m.duration.Record(ctx, elapsed.Seconds(), metric.WithAttributes(attribute.String("messaging.destination.name", topic)))
}
