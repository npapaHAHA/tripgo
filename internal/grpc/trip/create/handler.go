package create

import (
	"context"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	pb "github.com/npapaHAHA/tripgo/internal/generated/trip/v1"
	tripgrpc "github.com/npapaHAHA/tripgo/internal/grpc/trip"
	"github.com/npapaHAHA/tripgo/internal/model"
)

//go:generate go tool mockgen -source handler.go -destination mocks_test.go -package create_test
type usecase interface {
	Execute(context.Context, model.CreateTripInput) (trip.Trip, error)
}
type Handler struct{ uc usecase }

func New(uc usecase) *Handler { return &Handler{uc: uc} }
func (h *Handler) CreateTrip(ctx context.Context, in *pb.CreateTripRequest) (*pb.Trip, error) {
	user, err := tripgrpc.ID(in.GetUserId())
	if err != nil {
		return nil, err
	}
	driver, err := tripgrpc.ID(in.GetDriverId())
	if err != nil {
		return nil, err
	}
	start, err := tripgrpc.Coordinates(in.GetStartPoint())
	if err != nil {
		return nil, err
	}
	end, err := tripgrpc.Coordinates(in.GetEndPoint())
	if err != nil {
		return nil, err
	}
	value, err := h.uc.Execute(ctx, model.CreateTripInput{UserID: user, DriverID: driver, StartPoint: start, EndPoint: end, Price: in.GetPrice()})
	if err != nil {
		return nil, tripgrpc.Error(err)
	}
	return tripgrpc.Trip(value), nil
}
