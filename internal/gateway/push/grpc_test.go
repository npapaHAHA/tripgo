package push_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/npapaHAHA/tripgo/internal/gateway/push"
	pb "github.com/npapaHAHA/tripgo/internal/generated/push/v1"
	"github.com/npapaHAHA/tripgo/internal/infra/resilience"
)

type pushServer struct {
	pb.UnimplementedPushServiceServer
	requests chan *pb.SendPushRequest
	contexts chan trace.SpanContext
	code     codes.Code
}

func (s *pushServer) SendPush(ctx context.Context, r *pb.SendPushRequest) (*pb.SendPushResponse, error) {
	s.requests <- r
	s.contexts <- trace.SpanContextFromContext(ctx)
	if s.code == codes.DeadlineExceeded {
		<-ctx.Done()
		return nil, status.Error(codes.DeadlineExceeded, "timeout")
	}
	if s.code == codes.ResourceExhausted {
		if err := grpc.SetHeader(ctx, metadata.Pairs("retry-after", "2")); err != nil {
			return nil, err
		}
	}
	if s.code != codes.OK {
		return nil, status.Error(s.code, "push failed")
	}
	return &pb.SendPushResponse{}, nil
}

func TestGRPCPush(t *testing.T) {
	for _, code := range []codes.Code{codes.OK, codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted} {
		t.Run(code.String(), func(t *testing.T) {
			provider := sdktrace.NewTracerProvider()
			defer func() { require.NoError(t, provider.Shutdown(context.WithoutCancel(t.Context()))) }()
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			endpoint := &pushServer{requests: make(chan *pb.SendPushRequest, 1), contexts: make(chan trace.SpanContext, 1), code: code}
			server := grpc.NewServer(grpc.StatsHandler(otelgrpc.NewServerHandler(otelgrpc.WithTracerProvider(provider), otelgrpc.WithPropagators(propagation.TraceContext{}))))
			pb.RegisterPushServiceServer(server, endpoint)
			stopped := make(chan struct{})
			go func() { defer close(stopped); _ = server.Serve(listener) }()
			defer func() { server.Stop(); <-stopped }()
			client, err := push.NewGRPC(listener.Addr().String(), 300*time.Millisecond, slog.New(slog.NewTextHandler(io.Discard, nil)), provider, noop.NewMeterProvider().Meter("test"))
			require.NoError(t, err)
			defer client.Close()
			ctx, span := provider.Tracer("test").Start(t.Context(), "request")
			defer span.End()
			id := uuid.MustParse("00000000-0000-4000-8000-000000000001")
			err = client.RequestPosition(ctx, id, id)
			require.Equal(t, code, status.Code(err))
			if code == codes.ResourceExhausted {
				var after *resilience.AfterError
				require.True(t, errors.As(err, &after))
				require.Equal(t, 2*time.Second, after.Delay)
			}
			select {
			case request := <-endpoint.requests:
				_, err := uuid.Parse(request.RequestId)
				require.NoError(t, err)
				require.Equal(t, id.String(), request.RecipientId)
				require.Equal(t, pb.PushKind_PUSH_KIND_REQUEST_POSITION, request.Kind)
				require.Equal(t, map[string]string{"trip_id": id.String()}, request.Data)
			case <-time.After(time.Second):
				t.Fatal("push not received")
			}
			remote := <-endpoint.contexts
			require.Equal(t, span.SpanContext().TraceID(), remote.TraceID())
			require.NotEqual(t, span.SpanContext().SpanID(), remote.SpanID())
		})
	}
}
