package kafka_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/mock/gomock"

	"github.com/npapaHAHA/tripgo/internal/infra/kafka"
)

const dlqTopic = "dlq"

func TestProcess(t *testing.T) {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	bad := errors.New("invalid command")
	unavailable := errors.New("unavailable")
	record := &kgo.Record{Topic: "commands", Partition: 2, Offset: 5, Key: []byte("driver"), Value: []byte("broken")}
	dlq := &kgo.Record{Topic: dlqTopic, Key: record.Key, Value: record.Value, Headers: []kgo.RecordHeader{{Key: "dlq.reason", Value: []byte("processing_failed")}, {Key: "dlq.error", Value: []byte(bad.Error())}, {Key: "dlq.original_topic", Value: []byte("commands")}, {Key: "dlq.original_partition", Value: []byte("2")}, {Key: "dlq.original_offset", Value: []byte("5")}, {Key: "dlq.occurred_at", Value: []byte(at.Format(time.RFC3339Nano))}}}

	cfg := kafka.Config{DLQTopic: dlqTopic, QueryTimeout: time.Second, Timeout: time.Second}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	tracer := noop.NewTracerProvider().Tracer("test")
	tests := []struct {
		name    string
		setup   func(*gomock.Controller) *kafka.Processor
		wantErr error
	}{
		{name: "success", setup: func(ctrl *gomock.Controller) *kafka.Processor {
			h, w, c, m := NewMockcommandHandler(ctrl), NewMockwriter(ctrl), NewMockcommitter(ctrl), NewMockconsumeMetrics(ctrl)
			gomock.InOrder(
				h.EXPECT().Handle(gomock.Any(), record.Key, record.Value).Return("ok", nil),
				c.EXPECT().CommitRecords(gomock.Any(), record).Return(nil),
				m.EXPECT().CommandConsumed(gomock.Any(), "ok"),
			)
			return kafka.NewProcessor(h, w, c, m, logger, tracer, cfg, func() time.Time { return at })
		}},
		{name: "duplicate", setup: func(ctrl *gomock.Controller) *kafka.Processor {
			h, w, c, m := NewMockcommandHandler(ctrl), NewMockwriter(ctrl), NewMockcommitter(ctrl), NewMockconsumeMetrics(ctrl)
			gomock.InOrder(
				h.EXPECT().Handle(gomock.Any(), record.Key, record.Value).Return("duplicate", nil),
				c.EXPECT().CommitRecords(gomock.Any(), record).Return(nil),
				m.EXPECT().CommandConsumed(gomock.Any(), "duplicate"),
			)
			return kafka.NewProcessor(h, w, c, m, logger, tracer, cfg, func() time.Time { return at })
		}},
		{name: "DLQ before commit", setup: func(ctrl *gomock.Controller) *kafka.Processor {
			h, w, c, m := NewMockcommandHandler(ctrl), NewMockwriter(ctrl), NewMockcommitter(ctrl), NewMockconsumeMetrics(ctrl)
			gomock.InOrder(
				h.EXPECT().Handle(gomock.Any(), record.Key, record.Value).Return("", bad),
				w.EXPECT().Send(gomock.Any(), dlq).Return(nil),
				c.EXPECT().CommitRecords(gomock.Any(), record).Return(nil),
				m.EXPECT().CommandConsumed(gomock.Any(), dlqTopic),
			)
			return kafka.NewProcessor(h, w, c, m, logger, tracer, cfg, func() time.Time { return at })
		}},
		{name: "DLQ failure does not commit", wantErr: unavailable, setup: func(ctrl *gomock.Controller) *kafka.Processor {
			h, w, c, m := NewMockcommandHandler(ctrl), NewMockwriter(ctrl), NewMockcommitter(ctrl), NewMockconsumeMetrics(ctrl)
			gomock.InOrder(
				h.EXPECT().Handle(gomock.Any(), record.Key, record.Value).Return("", bad),
				w.EXPECT().Send(gomock.Any(), dlq).Return(unavailable),
			)
			return kafka.NewProcessor(h, w, c, m, logger, tracer, cfg, func() time.Time { return at })
		}},
		{name: "commit failure", wantErr: unavailable, setup: func(ctrl *gomock.Controller) *kafka.Processor {
			h, w, c, m := NewMockcommandHandler(ctrl), NewMockwriter(ctrl), NewMockcommitter(ctrl), NewMockconsumeMetrics(ctrl)
			gomock.InOrder(
				h.EXPECT().Handle(gomock.Any(), record.Key, record.Value).Return("ok", nil),
				c.EXPECT().CommitRecords(gomock.Any(), record).Return(unavailable),
			)
			return kafka.NewProcessor(h, w, c, m, logger, tracer, cfg, func() time.Time { return at })
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.setup(gomock.NewController(t))
			require.ErrorIs(t, p.Process(context.Background(), record), tt.wantErr)
		})
	}
}

func TestDatabaseTimeoutStillSendsDLQ(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl := gomock.NewController(t)
		handler, writer, commit, metrics := NewMockcommandHandler(ctrl), NewMockwriter(ctrl), NewMockcommitter(ctrl), NewMockconsumeMetrics(ctrl)
		at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		record := &kgo.Record{Topic: "commands", Key: []byte("driver"), Value: []byte("body")}
		dlq := &kgo.Record{Topic: dlqTopic, Key: record.Key, Value: record.Value, Headers: []kgo.RecordHeader{{Key: "dlq.reason", Value: []byte("processing_failed")}, {Key: "dlq.error", Value: []byte(context.DeadlineExceeded.Error())}, {Key: "dlq.original_topic", Value: []byte("commands")}, {Key: "dlq.original_partition", Value: []byte("0")}, {Key: "dlq.original_offset", Value: []byte("0")}, {Key: "dlq.occurred_at", Value: []byte(at.Format(time.RFC3339Nano))}}}
		gomock.InOrder(
			handler.EXPECT().Handle(gomock.Any(), record.Key, record.Value).Do(func(ctx context.Context, _, _ []byte) { <-ctx.Done() }).Return("", context.DeadlineExceeded),
			writer.EXPECT().Send(gomock.Any(), dlq).Do(func(ctx context.Context, _ *kgo.Record) { require.NoError(t, ctx.Err()) }).Return(nil),
			commit.EXPECT().CommitRecords(gomock.Any(), record).Do(func(ctx context.Context, _ ...*kgo.Record) { require.NoError(t, ctx.Err()) }).Return(nil),
			metrics.EXPECT().CommandConsumed(gomock.Any(), dlqTopic),
		)
		processor := kafka.NewProcessor(handler, writer, commit, metrics, slog.New(slog.NewTextHandler(io.Discard, nil)), noop.NewTracerProvider().Tracer("test"), kafka.Config{DLQTopic: dlqTopic, QueryTimeout: time.Second, Timeout: time.Second}, func() time.Time { return at })
		require.NoError(t, processor.Process(context.Background(), record))
	})
}

func TestCanceledBeforeProcessing(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ctrl := gomock.NewController(t)
	processor := kafka.NewProcessor(
		NewMockcommandHandler(ctrl), NewMockwriter(ctrl), NewMockcommitter(ctrl), NewMockconsumeMetrics(ctrl),
		slog.New(slog.NewTextHandler(io.Discard, nil)), noop.NewTracerProvider().Tracer("test"),
		kafka.Config{QueryTimeout: time.Second, Timeout: time.Second}, time.Now,
	)
	require.ErrorIs(t, processor.Process(ctx, &kgo.Record{}), context.Canceled)
}
