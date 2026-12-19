package finish_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/npapaHAHA/tripgo/internal/domain/event"
	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	"github.com/npapaHAHA/tripgo/internal/usecase/trip/finish"
)

func TestFinishSavesOutbox(t *testing.T) {
	id := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	eventID := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	userID := uuid.MustParse("00000000-0000-4000-8000-000000000003")
	driverID := uuid.MustParse("00000000-0000-4000-8000-000000000004")
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	active := trip.Trip{ID: id, UserID: userID, DriverID: driverID, Price: 100, Status: trip.StatusActive, StartedAt: at.Add(-time.Hour)}
	completed := active
	completed.Status = trip.StatusCompleted
	completed.FinishedAt = &at
	previous := trip.StatusActive
	failure := errors.New("outbox unavailable")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	body := []byte(fmt.Sprintf(`{"event_id":"%s","event_type":"trip.completed","trip_id":"%s","user_id":"%s","driver_id":"%s","price":100,"started_at":"2026-01-01T11:00:00Z","finished_at":"2026-01-01T12:00:00Z","occurred_at":"2026-01-01T12:00:00Z"}`, eventID, id, userID, driverID))
	outgoing := event.Outbox{ID: eventID, TripID: id, EventType: "trip.completed", Payload: body, CreatedAt: at}
	tests := []struct {
		name    string
		setup   func(*gomock.Controller) *finish.UseCase
		want    trip.Trip
		wantErr error
	}{
		{name: "success", want: completed, setup: func(ctrl *gomock.Controller) *finish.UseCase {
			repo, store, metrics := NewMocktripRepository(ctrl), NewMockeventStore(ctrl), NewMockmetrics(ctrl)
			gomock.InOrder(
				repo.EXPECT().GetByID(gomock.Any(), id).Return(active, nil),
				repo.EXPECT().Finish(gomock.Any(), id, at).Return(completed, nil),
				repo.EXPECT().AddStatusHistory(gomock.Any(), id, &previous, trip.StatusCompleted, "trip completed").Return(nil),
				store.EXPECT().Save(gomock.Any(), outgoing).Return(nil),
				metrics.EXPECT().TripCompleted(gomock.Any()),
			)
			return finish.WithOutbox(finish.New(repo, txStub{}, time.Second, logger, metrics, func() time.Time { return at }), store, func() uuid.UUID { return eventID })
		}},
		{name: "outbox failure prevents completion", wantErr: failure, setup: func(ctrl *gomock.Controller) *finish.UseCase {
			repo, store, metrics := NewMocktripRepository(ctrl), NewMockeventStore(ctrl), NewMockmetrics(ctrl)
			gomock.InOrder(
				repo.EXPECT().GetByID(gomock.Any(), id).Return(active, nil),
				repo.EXPECT().Finish(gomock.Any(), id, at).Return(completed, nil),
				repo.EXPECT().AddStatusHistory(gomock.Any(), id, &previous, trip.StatusCompleted, "trip completed").Return(nil),
				store.EXPECT().Save(gomock.Any(), outgoing).Return(failure),
			)
			return finish.WithOutbox(finish.New(repo, txStub{}, time.Second, logger, metrics, func() time.Time { return at }), store, func() uuid.UUID { return eventID })
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := tt.setup(gomock.NewController(t))
			got, err := uc.Execute(context.Background(), id)
			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.want, got)
		})
	}
}
