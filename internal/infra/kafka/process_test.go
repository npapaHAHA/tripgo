package kafka_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/mock/gomock"

	"github.com/npapaHAHA/tripgo/internal/infra/kafka"
)

func TestProcess(t *testing.T) {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	bad := errors.New("invalid command")
	unavailable := errors.New("unavailable")
	record := &kgo.Record{Topic: "commands", Partition: 2, Offset: 5, Key: []byte("driver"), Value: []byte("broken")}
	dlq := &kgo.Record{Topic: "dlq", Key: record.Key, Value: record.Value, Headers: []kgo.RecordHeader{{Key: "dlq.reason", Value: []byte("processing_failed")}, {Key: "dlq.error", Value: []byte(bad.Error())}, {Key: "dlq.original_topic", Value: []byte("commands")}, {Key: "dlq.original_partition", Value: []byte("2")}, {Key: "dlq.original_offset", Value: []byte("5")}, {Key: "dlq.occurred_at", Value: []byte(at.Format(time.RFC3339Nano))}}}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	tracer := noop.NewTracerProvider().Tracer("test")
	tests := []struct {
		name    string
		setup   func(*gomock.Controller) *kafka.Processor
		wantErr error
	}{
		{name: "success", setup: func(ctrl *gomock.Controller) *kafka.Processor {
			h, w, c, m := NewMockcommandHandler(ctrl), NewMockwriter(ctrl), NewMockcommitter(ctrl), NewMockconsumeMetrics(ctrl)
			gomock.InOrder(h.EXPECT().Handle(gomock.Any(), record.Key, record.Value).Return("ok", nil), c.EXPECT().CommitRecords(gomock.Any(), record).Return(nil), m.EXPECT().CommandConsumed(gomock.Any(), "ok"))
			return kafka.NewProcessor(h, w, c, m, logger, tracer, "dlq", func() time.Time { return at })
		}},
		{name: "duplicate", setup: func(ctrl *gomock.Controller) *kafka.Processor {
			h, w, c, m := NewMockcommandHandler(ctrl), NewMockwriter(ctrl), NewMockcommitter(ctrl), NewMockconsumeMetrics(ctrl)
			gomock.InOrder(h.EXPECT().Handle(gomock.Any(), record.Key, record.Value).Return("duplicate", nil), c.EXPECT().CommitRecords(gomock.Any(), record).Return(nil), m.EXPECT().CommandConsumed(gomock.Any(), "duplicate"))
			return kafka.NewProcessor(h, w, c, m, logger, tracer, "dlq", func() time.Time { return at })
		}},
		{name: "DLQ before commit", setup: func(ctrl *gomock.Controller) *kafka.Processor {
			h, w, c, m := NewMockcommandHandler(ctrl), NewMockwriter(ctrl), NewMockcommitter(ctrl), NewMockconsumeMetrics(ctrl)
			gomock.InOrder(h.EXPECT().Handle(gomock.Any(), record.Key, record.Value).Return("", bad), w.EXPECT().Send(gomock.Any(), dlq).Return(nil), c.EXPECT().CommitRecords(gomock.Any(), record).Return(nil), m.EXPECT().CommandConsumed(gomock.Any(), "dlq"))
			return kafka.NewProcessor(h, w, c, m, logger, tracer, "dlq", func() time.Time { return at })
		}},
		{name: "DLQ failure does not commit", wantErr: unavailable, setup: func(ctrl *gomock.Controller) *kafka.Processor {
			h, w, c, m := NewMockcommandHandler(ctrl), NewMockwriter(ctrl), NewMockcommitter(ctrl), NewMockconsumeMetrics(ctrl)
			gomock.InOrder(h.EXPECT().Handle(gomock.Any(), record.Key, record.Value).Return("", bad), w.EXPECT().Send(gomock.Any(), dlq).Return(unavailable))
			return kafka.NewProcessor(h, w, c, m, logger, tracer, "dlq", func() time.Time { return at })
		}},
		{name: "commit failure", wantErr: unavailable, setup: func(ctrl *gomock.Controller) *kafka.Processor {
			h, w, c, m := NewMockcommandHandler(ctrl), NewMockwriter(ctrl), NewMockcommitter(ctrl), NewMockconsumeMetrics(ctrl)
			gomock.InOrder(h.EXPECT().Handle(gomock.Any(), record.Key, record.Value).Return("ok", nil), c.EXPECT().CommitRecords(gomock.Any(), record).Return(unavailable))
			return kafka.NewProcessor(h, w, c, m, logger, tracer, "dlq", func() time.Time { return at })
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.setup(gomock.NewController(t))
			require.ErrorIs(t, p.Process(context.Background(), record), tt.wantErr)
		})
	}
}
