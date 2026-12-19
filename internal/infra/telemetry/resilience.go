package telemetry

import (
	"context"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type resilienceMetrics struct {
	retry, limit, transitions, outbox metric.Int64Counter
	pending                           atomic.Int64
	state                             atomic.Int64
	age                               metric.Float64Histogram
}

func newResilienceMetrics(m metric.Meter) (*resilienceMetrics, error) {
	var v resilienceMetrics
	for _, setting := range []struct {
		name string
		out  *metric.Int64Counter
	}{{"tripgo.retry.attempts", &v.retry}, {"tripgo.ratelimit.decisions", &v.limit}, {"tripgo.circuitbreaker.transitions", &v.transitions}, {"tripgo.outbox.published", &v.outbox}} {
		counter, err := m.Int64Counter(setting.name)
		if err != nil {
			return nil, err
		}
		*setting.out = counter
	}
	age, err := m.Float64Histogram("tripgo.outbox.age", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	v.age = age
	pending, err := m.Int64ObservableGauge("tripgo.outbox.pending")
	if err != nil {
		return nil, err
	}
	state, err := m.Int64ObservableGauge("tripgo.circuitbreaker.state")
	if err != nil {
		return nil, err
	}
	_, err = m.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		o.ObserveInt64(pending, v.pending.Load())
		o.ObserveInt64(state, v.state.Load())
		return nil
	}, pending, state)
	return &v, err
}

func (m *resilienceMetrics) Retry(ctx context.Context, operation, outcome string) {
	m.retry.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", operation), attribute.String("outcome", outcome)))
}

func (m *resilienceMetrics) Limit(ctx context.Context, operation, result string) {
	m.limit.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", operation), attribute.String("result", result)))
}

func (m *resilienceMetrics) BreakerState(ctx context.Context, state string) {
	value := int64(0)
	if state == "open" {
		value = 1
	}
	if state == "half-open" {
		value = 2
	}
	m.state.Store(value)
	m.transitions.Add(ctx, 1, metric.WithAttributes(attribute.String("state", state)))
}

func (m *resilienceMetrics) OutboxResult(ctx context.Context, result string) {
	m.outbox.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

func (m *resilienceMetrics) OutboxPending(ctx context.Context, count int64, age time.Duration) {
	m.pending.Store(count)
	m.age.Record(ctx, age.Seconds())
}

func (t *Telemetry) OutboxResult(ctx context.Context, result string) {
	t.resilienceMetrics.OutboxResult(ctx, result)
	t.EventPublished(ctx, result)
}
