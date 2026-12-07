package grpcapi

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"

	pb "github.com/npapaHAHA/tripgo/internal/generated/trip/v1"
	"github.com/npapaHAHA/tripgo/internal/grpc/trip/add"
	"github.com/npapaHAHA/tripgo/internal/grpc/trip/create"
	"github.com/npapaHAHA/tripgo/internal/grpc/trip/finish"
	"github.com/npapaHAHA/tripgo/internal/grpc/trip/get"
	"github.com/npapaHAHA/tripgo/internal/grpc/trip/list"
	"github.com/npapaHAHA/tripgo/internal/grpc/trip/watch"
)

type service struct {
	pb.UnimplementedTripServiceServer
	*create.Handler
	Get    *get.Handler
	Finish *finish.Handler
	Add    *add.Handler
	List   *list.Handler
	Watch  *watch.Handler
}

func (s *service) CreateTrip(ctx context.Context, r *pb.CreateTripRequest) (*pb.Trip, error) {
	return s.Handler.CreateTrip(ctx, r)
}

func (s *service) GetTrip(ctx context.Context, r *pb.GetTripRequest) (*pb.Trip, error) {
	return s.Get.GetTrip(ctx, r)
}

func (s *service) FinishTrip(ctx context.Context, r *pb.FinishTripRequest) (*pb.Trip, error) {
	return s.Finish.FinishTrip(ctx, r)
}

func (s *service) AddPosition(ctx context.Context, r *pb.AddPositionRequest) (*pb.Position, error) {
	return s.Add.AddPosition(ctx, r)
}

func (s *service) ListPositions(ctx context.Context, r *pb.ListPositionsRequest) (*pb.ListPositionsResponse, error) {
	return s.List.ListPositions(ctx, r)
}

func New(c *create.Handler, g *get.Handler, f *finish.Handler, a *add.Handler, l *list.Handler, w *watch.Handler, logger *slog.Logger, tp trace.TracerProvider, meter metric.Meter) (*grpc.Server, error) {
	duration, err := meter.Float64Histogram("rpc.server.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	server := grpc.NewServer(grpc.StatsHandler(otelgrpc.NewServerHandler(otelgrpc.WithTracerProvider(tp), otelgrpc.WithPropagators(propagation.TraceContext{}))), grpc.StreamInterceptor(
		func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) (err error) {
			start := time.Now()
			defer func() {
				if v := recover(); v != nil {
					logger.ErrorContext(stream.Context(), "gRPC stream panic", "panic", v)
					err = status.Error(codes.Internal, "internal error")
				}
				duration.Record(stream.Context(), time.Since(start).Seconds(), metric.WithAttributes(attribute.String("rpc.method", info.FullMethod), attribute.String("rpc.grpc.status_code", status.Code(err).String())))
				logger.InfoContext(stream.Context(), "gRPC stream", "method", info.FullMethod, "code", status.Code(err).String())
			}()
			return next(srv, stream)
		},
	), grpc.UnaryInterceptor(
		func(ctx context.Context, r any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (out any, err error) {
			start := time.Now()
			defer func() {
				if v := recover(); v != nil {
					logger.ErrorContext(ctx, "gRPC panic", "panic", v)
					err = status.Error(codes.Internal, "internal error")
				}
				duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attribute.String("rpc.method", info.FullMethod), attribute.String("rpc.grpc.status_code", status.Code(err).String())))
				logger.InfoContext(ctx, "gRPC request", "method", info.FullMethod, "code", status.Code(err).String())
			}()
			return next(ctx, r)
		},
	))
	pb.RegisterTripServiceServer(server, &service{Handler: c, Get: g, Finish: f, Add: a, List: l, Watch: w})
	h := health.NewServer()
	h.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(server, h)
	reflection.Register(server)
	return server, nil
}

func (s *service) WatchTripPositions(in *pb.WatchTripPositionsRequest, stream grpc.ServerStreamingServer[pb.Position]) error {
	return s.Watch.WatchTripPositions(in, stream)
}
