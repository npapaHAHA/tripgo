package kafka

import (
	"context"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/npapaHAHA/tripgo/internal/domain/event"
)

//go:generate go tool mockgen -source outbox.go -destination mocks_test.go -package kafka_test
type writer interface {
	Send(context.Context, *kgo.Record) error
}
type OutboxPublisher struct {
	writer writer
	topic  string
	tracer trace.Tracer
}

func NewOutboxPublisher(w writer, topic string, tracer trace.Tracer) *OutboxPublisher {
	return &OutboxPublisher{writer: w, topic: topic, tracer: tracer}
}

func (p *OutboxPublisher) Send(ctx context.Context, e event.Outbox) error {
	ctx = propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{"traceparent": e.TraceParent, "tracestate": e.TraceState})
	ctx, span := p.tracer.Start(ctx, "publish", trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(attribute.String("messaging.destination.name", p.topic)))
	defer span.End()
	record := &kgo.Record{Topic: p.topic, Key: []byte(e.TripID.String()), Value: e.Payload, Headers: []kgo.RecordHeader{{Key: "event_type", Value: []byte(e.EventType)}, {Key: "event_id", Value: []byte(e.ID.String())}, {Key: "content-type", Value: []byte("application/json")}}}
	propagation.TraceContext{}.Inject(ctx, headers{record})
	err := p.writer.Send(ctx, record)
	if err != nil {
		span.RecordError(err)
	}
	return err
}
