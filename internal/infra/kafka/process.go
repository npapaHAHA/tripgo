//go:generate go tool mockgen -source process.go -destination process_mocks_test.go -package kafka_test
package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

type commandHandler interface {
	Handle(context.Context, []byte, []byte) (string, error)
}
type committer interface {
	CommitRecords(context.Context, ...*kgo.Record) error
}
type (
	consumeMetrics interface{ CommandConsumed(context.Context, string) }
	Processor      struct {
		handler   commandHandler
		writer    writer
		committer committer
		metrics   consumeMetrics
		logger    *slog.Logger
		tracer    trace.Tracer
		dlqTopic  string
		now       func() time.Time
	}
)

func NewProcessor(h commandHandler, w writer, c committer, m consumeMetrics, l *slog.Logger, t trace.Tracer, dlq string, now func() time.Time) *Processor {
	return &Processor{handler: h, writer: w, committer: c, metrics: m, logger: l, tracer: t, dlqTopic: dlq, now: now}
}

func (c *Processor) Process(ctx context.Context, r *kgo.Record) error {
	ctx = propagation.TraceContext{}.Extract(ctx, headers{r})
	ctx, span := c.tracer.Start(ctx, "consume", trace.WithSpanKind(trace.SpanKindConsumer), trace.WithAttributes(attribute.String("messaging.destination.name", r.Topic)))
	defer span.End()
	result, err := c.handler.Handle(ctx, r.Key, r.Value)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		span.RecordError(err)
		c.logger.ErrorContext(ctx, "command processing failed", "error", err)
		copyRecord := &kgo.Record{Topic: c.dlqTopic, Key: r.Key, Value: r.Value, Headers: append([]kgo.RecordHeader(nil), r.Headers...)}
		copyRecord.Headers = append(copyRecord.Headers,
			kgo.RecordHeader{Key: "dlq.reason", Value: []byte("processing_failed")},
			kgo.RecordHeader{Key: "dlq.error", Value: []byte(err.Error())},
			kgo.RecordHeader{Key: "dlq.original_topic", Value: []byte(r.Topic)},
			kgo.RecordHeader{Key: "dlq.original_partition", Value: []byte(strconv.Itoa(int(r.Partition)))},
			kgo.RecordHeader{Key: "dlq.original_offset", Value: []byte(strconv.FormatInt(r.Offset, 10))},
			kgo.RecordHeader{Key: "dlq.occurred_at", Value: []byte(c.now().UTC().Format(time.RFC3339Nano))},
		)
		if err := c.writer.Send(ctx, copyRecord); err != nil {
			return fmt.Errorf("publish DLQ: %w", err)
		}
		result = "dlq"
	}
	if err := c.committer.CommitRecords(ctx, r); err != nil {
		return fmt.Errorf("commit command: %w", err)
	}
	c.metrics.CommandConsumed(ctx, result)
	return nil
}
