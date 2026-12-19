package tripcommands_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/npapaHAHA/tripgo/internal/consumer/tripcommands"
	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	"github.com/npapaHAHA/tripgo/internal/model"
)

type transaction struct{}

func (transaction) Do(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
func TestHandle(t *testing.T) {
	id := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	input := model.CreateTripInput{UserID: id, DriverID: id, Price: 100}
	body := []byte(`{"command_id":"00000000-0000-4000-8000-000000000001","user_id":"00000000-0000-4000-8000-000000000001","driver_id":"00000000-0000-4000-8000-000000000001","start_point":{"latitude":0,"longitude":0},"end_point":{"latitude":0,"longitude":0},"price":100,"issued_at":"2026-01-01T00:00:00Z"}`)
	failure := errors.New("storage failed")
	tests := []struct {
		name    string
		setup   func(*gomock.Controller) *tripcommands.Handler
		body    []byte
		want    string
		wantErr bool
	}{
		{name: "success", body: body, want: "ok", setup: func(ctrl *gomock.Controller) *tripcommands.Handler {
			repo := NewMockrepository(ctrl)
			uc := NewMockcreator(ctrl)
			gomock.InOrder(repo.EXPECT().CommandProcessed(gomock.Any(), id).Return(false, nil), uc.EXPECT().Execute(gomock.Any(), input).Return(trip.Trip{ID: id}, nil), repo.EXPECT().SaveCommand(gomock.Any(), id, id).Return(nil))
			return tripcommands.New(uc, repo, transaction{})
		}},
		{name: "duplicate", body: body, want: "duplicate", setup: func(ctrl *gomock.Controller) *tripcommands.Handler {
			repo := NewMockrepository(ctrl)
			uc := NewMockcreator(ctrl)
			repo.EXPECT().CommandProcessed(gomock.Any(), id).Return(true, nil)
			return tripcommands.New(uc, repo, transaction{})
		}},
		{name: "creation failed", body: body, wantErr: true, setup: func(ctrl *gomock.Controller) *tripcommands.Handler {
			repo := NewMockrepository(ctrl)
			uc := NewMockcreator(ctrl)
			gomock.InOrder(repo.EXPECT().CommandProcessed(gomock.Any(), id).Return(false, nil), uc.EXPECT().Execute(gomock.Any(), input).Return(trip.Trip{}, failure))
			return tripcommands.New(uc, repo, transaction{})
		}},
		{name: "bad JSON", body: []byte("{"), wantErr: true, setup: func(ctrl *gomock.Controller) *tripcommands.Handler {
			return tripcommands.New(NewMockcreator(ctrl), NewMockrepository(ctrl), NewMocktxManager(ctrl))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.setup(gomock.NewController(t)).Handle(context.Background(), []byte(id.String()), tt.body)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, tt.want, got)
			}
		})
	}
}
