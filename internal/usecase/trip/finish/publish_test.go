package finish_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	"github.com/npapaHAHA/tripgo/internal/usecase/trip/finish"
)

func TestPublishing(t *testing.T) {
	value := trip.Trip{ID: uuid.New(), Status: trip.StatusCompleted}
	failure := errors.New("broker unavailable")

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	tests := []struct {
		name    string
		setup   func(*gomock.Controller) *finish.Publishing
		want    trip.Trip
		wantErr error
	}{
		{name: "success", want: value, setup: func(ctrl *gomock.Controller) *finish.Publishing {
			uc, p, m := NewMockfinisher(ctrl), NewMockpublisher(ctrl), NewMockeventMetrics(ctrl)
			gomock.InOrder(uc.EXPECT().Execute(gomock.Any(), value.ID).Return(value, nil), p.EXPECT().Completed(gomock.Any(), value).Return(nil), m.EXPECT().EventPublished(gomock.Any(), "ok"))
			return finish.WithPublisher(uc, p, m, logger, time.Second)
		}},
		{name: "broker failure still returns trip", want: value, setup: func(ctrl *gomock.Controller) *finish.Publishing {
			uc, p, m := NewMockfinisher(ctrl), NewMockpublisher(ctrl), NewMockeventMetrics(ctrl)
			gomock.InOrder(uc.EXPECT().Execute(gomock.Any(), value.ID).Return(value, nil), p.EXPECT().Completed(gomock.Any(), value).Return(failure), m.EXPECT().EventPublished(gomock.Any(), "error"))
			return finish.WithPublisher(uc, p, m, logger, time.Second)
		}},
		{name: "failed finish does not publish", wantErr: trip.ErrTripCompleted, setup: func(ctrl *gomock.Controller) *finish.Publishing {
			uc, p, m := NewMockfinisher(ctrl), NewMockpublisher(ctrl), NewMockeventMetrics(ctrl)
			uc.EXPECT().Execute(gomock.Any(), value.ID).Return(trip.Trip{}, trip.ErrTripCompleted)
			return finish.WithPublisher(uc, p, m, logger, time.Second)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := tt.setup(gomock.NewController(t))
			got, err := uc.Execute(context.Background(), value.ID)
			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.want, got)
		})
	}
}
