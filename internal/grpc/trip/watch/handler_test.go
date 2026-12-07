package watch_test

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	pb "github.com/npapaHAHA/tripgo/internal/generated/trip/v1"
	"github.com/npapaHAHA/tripgo/internal/grpc/trip/watch"
	positions "github.com/npapaHAHA/tripgo/internal/usecase/position/watch"
)

type server struct {
	pb.UnimplementedTripServiceServer
	handler *watch.Handler
}

func (s *server) WatchTripPositions(r *pb.WatchTripPositionsRequest, stream grpc.ServerStreamingServer[pb.Position]) error {
	return s.handler.WatchTripPositions(r, stream)
}
func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }
func TestStream(t *testing.T) {
	const disconnected = "client disconnect"
	for _, name := range []string{"finish", disconnected, "service shutdown"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			id := uuid.New()
			ready := make(chan struct{})
			get := NewMockgetter(gomock.NewController(t))
			get.EXPECT().Execute(gomock.Any(), id).Do(func(context.Context, uuid.UUID) { close(ready) }).Return(trip.Trip{ID: id, Status: trip.StatusActive}, nil)
			hub := positions.New(2)
			defer hub.Close()
			listener := bufconn.Listen(1024 * 1024)
			service := grpc.NewServer()
			pb.RegisterTripServiceServer(service, &server{handler: watch.New(get, hub)})
			stopped := make(chan struct{})
			go func() { defer close(stopped); _ = service.Serve(listener) }()
			defer func() { service.Stop(); _ = listener.Close(); <-stopped }()
			conn, err := grpc.NewClient("passthrough:///test", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
			require.NoError(t, err)
			defer conn.Close()
			stream, err := pb.NewTripServiceClient(conn).WatchTripPositions(ctx, &pb.WatchTripPositionsRequest{TripId: id.String()})
			require.NoError(t, err)
			select {
			case <-ready:
			case <-ctx.Done():
				t.Fatal("subscription not opened")
			}
			hub.Publish(trip.Position{ID: 42, TripID: id})
			p, err := stream.Recv()
			require.NoError(t, err)
			require.EqualValues(t, 42, p.Id)
			require.Equal(t, id.String(), p.TripId)
			switch name {
			case "finish":
				hub.Finish(id)
			case disconnected:
				cancel()
			case "service shutdown":
				hub.Close()
			}
			_, err = stream.Recv()
			if name == disconnected {
				require.Error(t, err)
			} else {
				require.ErrorIs(t, err, io.EOF)
			}
		})
	}
}
