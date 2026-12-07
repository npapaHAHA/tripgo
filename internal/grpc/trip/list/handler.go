package list

import (
	"context"

	"github.com/google/uuid"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	pb "github.com/npapaHAHA/tripgo/internal/generated/trip/v1"
	tripgrpc "github.com/npapaHAHA/tripgo/internal/grpc/trip"
)

//go:generate go tool mockgen -source handler.go -destination mocks_test.go -package list_test
type usecase interface {
	Execute(context.Context, uuid.UUID) ([]trip.Position, error)
}
type Handler struct{ uc usecase }

func New(uc usecase) *Handler { return &Handler{uc: uc} }
func (h *Handler) ListPositions(ctx context.Context, in *pb.ListPositionsRequest) (*pb.ListPositionsResponse, error) {
	id, err := tripgrpc.ID(in.GetTripId())
	if err != nil {
		return nil, err
	}
	value, err := h.uc.Execute(ctx, id)
	if err != nil {
		return nil, tripgrpc.Error(err)
	}
	out := &pb.ListPositionsResponse{Positions: make([]*pb.Position, 0, len(value))}
	for _, p := range value {
		out.Positions = append(out.Positions, tripgrpc.Position(p))
	}
	return out, nil
}
