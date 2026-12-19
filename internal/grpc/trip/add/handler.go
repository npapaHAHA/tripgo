package add

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	pb "github.com/npapaHAHA/tripgo/internal/generated/trip/v1"
	tripgrpc "github.com/npapaHAHA/tripgo/internal/grpc/trip"
	"github.com/npapaHAHA/tripgo/internal/model"
)

//go:generate go tool mockgen -source handler.go -destination mocks_test.go -package add_test
type usecase interface {
	Execute(context.Context, model.CreatePositionInput) (trip.Position, error)
}
type Handler struct{ uc usecase }

func New(uc usecase) *Handler { return &Handler{uc: uc} }
func (h *Handler) AddPosition(ctx context.Context, in *pb.AddPositionRequest) (*pb.Position, error) {
	id, err := tripgrpc.ID(in.GetTripId())
	if err != nil {
		return nil, err
	}
	coordinates, err := tripgrpc.Coordinates(in.GetCoordinates())
	if err != nil {
		return nil, err
	}
	at := in.GetRecordedAt()
	if at == nil || at.CheckValid() != nil {
		return nil, status.Error(codes.InvalidArgument, "recorded_at required and must be valid")
	}
	value, err := h.uc.Execute(ctx, model.CreatePositionInput{TripID: id, Coordinates: coordinates, RecordedAt: at.AsTime()})
	if err != nil {
		return nil, tripgrpc.Error(err)
	}
	return tripgrpc.Position(value), nil
}
