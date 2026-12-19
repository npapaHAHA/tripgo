package list_test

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
	"github.com/npapaHAHA/tripgo/internal/grpc/trip/list"
)

func TestHandler(t *testing.T) {
	id := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	value := []trip.Position{{ID: 1, TripID: id}}
	input := id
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
			got, err := list.New(uc).ListPositions(context.Background(), &pb.ListPositionsRequest{TripId: id.String()})
			require.Equal(t, tt.code, status.Code(err))
			if tt.err == nil {
				require.True(t, proto.Equal(&pb.ListPositionsResponse{Positions: []*pb.Position{tripgrpc.Position(value[0])}}, got))
			} else {
				require.Nil(t, got)
				require.NotContains(t, err.Error(), "private database details")
			}
		})
	}
}

func TestNilRequest(t *testing.T) {
	uc := NewMockusecase(gomock.NewController(t))
	got, err := list.New(uc).ListPositions(context.Background(), nil)
	require.Nil(t, got)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}
