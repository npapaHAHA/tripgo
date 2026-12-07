//go:generate go tool mockgen -source handler.go -destination mocks_test.go -package watch_test
package watch

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	pb "github.com/npapaHAHA/tripgo/internal/generated/trip/v1"
	tripgrpc "github.com/npapaHAHA/tripgo/internal/grpc/trip"
	watchusecase "github.com/npapaHAHA/tripgo/internal/usecase/position/watch"
)

type (
	getter interface {
		Execute(context.Context, uuid.UUID) (trip.Trip, error)
	}
	Handler struct {
		get getter
		hub *watchusecase.Hub
	}
)

func New(get getter, hub *watchusecase.Hub) *Handler { return &Handler{get: get, hub: hub} }
func (h *Handler) WatchTripPositions(in *pb.WatchTripPositionsRequest, stream grpc.ServerStreamingServer[pb.Position]) error {
	id, err := tripgrpc.ID(in.GetTripId())
	if err != nil {
		return err
	}
	sub, cancel := h.hub.Subscribe(id)
	defer cancel()
	value, err := h.get.Execute(stream.Context(), id)
	if err != nil {
		return tripgrpc.Error(err)
	}
	if value.Status == trip.StatusCompleted {
		return nil
	}
	sent := make(chan error, 1)
	go func() {
		for {
			select {
			case <-stream.Context().Done():
				return
			case <-sub.Done:
				return
			case p := <-sub.Points:
				if err := stream.Send(tripgrpc.Position(p)); err != nil {
					sent <- err
					return
				}
			}
		}
	}()
	// Returning closes the RPC and releases a sender blocked by HTTP/2 flow control.
	for {
		select {
		case <-stream.Context().Done():
			return status.FromContextError(stream.Context().Err()).Err()
		case <-sub.Done:
			if sub.Err() != nil {
				return status.Error(codes.ResourceExhausted, sub.Err().Error())
			}
			return nil
		case err := <-sent:
			return err
		}
	}
}
