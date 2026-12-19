package kafka_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/mock/gomock"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	"github.com/npapaHAHA/tripgo/internal/infra/kafka"
)

func TestCompletedEvent(t *testing.T) {
	id := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	eventID := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	userID := uuid.MustParse("00000000-0000-4000-8000-000000000003")
	driverID := uuid.MustParse("00000000-0000-4000-8000-000000000004")
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	value := trip.Trip{ID: id, UserID: userID, DriverID: driverID, Price: 100, StartedAt: at.Add(-time.Hour), FinishedAt: &at}

	body := fmt.Sprintf(`{"event_id":"%s","event_type":"trip.completed","trip_id":"%s","user_id":"%s","driver_id":"%s","price":100,"started_at":"2026-01-01T11:00:00Z","finished_at":"2026-01-01T12:00:00Z","occurred_at":"2026-01-01T12:00:00Z"}`, eventID, id, userID, driverID)
	expected := &kgo.Record{Topic: "trip.events.v1", Key: []byte(id.String()), Value: []byte(body), Headers: []kgo.RecordHeader{{Key: "event_type", Value: []byte("trip.completed")}, {Key: "event_id", Value: []byte(eventID.String())}, {Key: "content-type", Value: []byte("application/json")}}}
	writer := NewMockwriter(gomock.NewController(t))
	writer.EXPECT().Send(gomock.Any(), expected).Return(nil)
	p := kafka.NewProducer(writer, "trip.events.v1", noop.NewTracerProvider().Tracer("test"), func() uuid.UUID { return eventID }, func() time.Time { return at })
	require.NoError(t, p.Completed(context.Background(), value))
}
