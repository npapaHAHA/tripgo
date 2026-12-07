//go:generate go tool mockgen -source producer.go -destination mocks_test.go -package kafka_test
package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
)

type writer interface {
	Send(context.Context, *kgo.Record) error
}
type Producer struct {
	writer writer
	topic  string
	tracer trace.Tracer
	newID  func() uuid.UUID
	now    func() time.Time
}

func NewProducer(writer writer, topic string, tracer trace.Tracer, newID func() uuid.UUID, now func() time.Time) *Producer {
	return &Producer{writer: writer, topic: topic, tracer: tracer, newID: newID, now: now}
}

type completedEvent struct {
	EventID    uuid.UUID `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     uuid.UUID `json:"trip_id"`
	UserID     uuid.UUID `json:"user_id"`
	DriverID   uuid.UUID `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

func (p *Producer) Completed(ctx context.Context, t trip.Trip) error {
	if t.FinishedAt == nil {
		return fmt.Errorf("completed trip requires finished_at")
	}
	ctx, span := p.tracer.Start(ctx, "publish", trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(attribute.String("messaging.destination.name", p.topic)))
	defer span.End()
	id := p.newID()
	body, err := json.Marshal(completedEvent{EventID: id, EventType: "trip.completed", TripID: t.ID, UserID: t.UserID, DriverID: t.DriverID, Price: t.Price, StartedAt: t.StartedAt.UTC(), FinishedAt: t.FinishedAt.UTC(), OccurredAt: p.now().UTC()})
	if err != nil {
		return err
	}
	record := &kgo.Record{Topic: p.topic, Key: []byte(t.ID.String()), Value: body, Headers: []kgo.RecordHeader{{Key: "event_type", Value: []byte("trip.completed")}, {Key: "event_id", Value: []byte(id.String())}, {Key: "content-type", Value: []byte("application/json")}}}
	propagation.TraceContext{}.Inject(ctx, headers{record})
	err = p.writer.Send(ctx, record)
	if err != nil {
		span.RecordError(err)
	}
	return err
}

type headers struct{ record *kgo.Record }

func (h headers) Get(key string) string {
	for _, v := range h.record.Headers {
		if v.Key == key {
			return string(v.Value)
		}
	}
	return ""
}

func (h headers) Set(key, value string) {
	h.record.Headers = append(h.record.Headers, kgo.RecordHeader{Key: key, Value: []byte(value)})
}

func (h headers) Keys() []string {
	keys := make([]string, 0, len(h.record.Headers))
	for _, v := range h.record.Headers {
		keys = append(keys, v.Key)
	}
	return keys
}
