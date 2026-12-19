package finish

import (
	"context"

	"github.com/google/uuid"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	pb "github.com/npapaHAHA/tripgo/internal/generated/trip/v1"
	tripgrpc "github.com/npapaHAHA/tripgo/internal/grpc/trip"
)

//go:generate go tool mockgen -source handler.go -destination mocks_test.go -package finish_test
type usecase interface {
	Execute(context.Context, uuid.UUID) (trip.Trip, error)
}
type Handler struct{ uc usecase }

func New(uc usecase) *Handler { return &Handler{uc: uc} }
func (h *Handler) FinishTrip(ctx context.Context, in *pb.FinishTripRequest) (*pb.Trip, error) {
	id, err := tripgrpc.ID(in.GetTripId())
	if err != nil {
		return nil, err
	}
	value, err := h.uc.Execute(ctx, id)
	if err != nil {
		return nil, tripgrpc.Error(err)
	}
	return tripgrpc.Trip(value), nil
}
