package create_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	pb "github.com/npapaHAHA/tripgo/internal/generated/trip/v1"
	tripgrpc "github.com/npapaHAHA/tripgo/internal/grpc/trip"
	"github.com/npapaHAHA/tripgo/internal/grpc/trip/create"
	"github.com/npapaHAHA/tripgo/internal/model"
)

func TestHandler(t *testing.T) {
	id := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	value := trip.Trip{ID: id, Status: trip.StatusActive}
	input := model.CreateTripInput{UserID: id, DriverID: id, StartPoint: trip.Coordinates{}, EndPoint: trip.Coordinates{}, Price: 100}
	tests := []struct {
		name string
		err  error
		code codes.Code
	}{
		{name: "success"},
		{name: "validation", err: &trip.ValidationError{Field: "price", Message: "invalid"}, code: codes.InvalidArgument},
		{name: "missing", err: trip.ErrTripNotFound, code: codes.NotFound},
		{name: "completed", err: trip.ErrTripCompleted, code: codes.FailedPrecondition},
		{name: "busy", err: trip.ErrDriverBusy, code: codes.AlreadyExists},
		{name: "internal", err: errors.New("private database details"), code: codes.Internal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := NewMockusecase(gomock.NewController(t))
			uc.EXPECT().Execute(gomock.Any(), input).Return(value, tt.err)
			got, err := create.New(uc).CreateTrip(context.Background(), &pb.CreateTripRequest{UserId: id.String(), DriverId: id.String(), StartPoint: &pb.Coordinates{}, EndPoint: &pb.Coordinates{}, Price: 100})
			require.Equal(t, tt.code, status.Code(err))
			if tt.err == nil {
				require.True(t, proto.Equal(tripgrpc.Trip(value), got))
			} else {
				require.Nil(t, got)
				require.NotContains(t, err.Error(), "private database details")
			}
		})
	}
}

func TestNilRequest(t *testing.T) {
	uc := NewMockusecase(gomock.NewController(t))
	got, err := create.New(uc).CreateTrip(context.Background(), nil)
	require.Nil(t, got)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}
