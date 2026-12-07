package push

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pb "github.com/npapaHAHA/tripgo/internal/generated/push/v1"
)

type GRPCClient struct {
	conn     *grpc.ClientConn
	client   pb.PushServiceClient
	timeout  time.Duration
	logger   *slog.Logger
	duration metric.Float64Histogram
}

func NewGRPC(addr string, timeout time.Duration, logger *slog.Logger, tp trace.TracerProvider, meter metric.Meter) (*GRPCClient, error) {
	duration, err := meter.Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithStatsHandler(otelgrpc.NewClientHandler(otelgrpc.WithTracerProvider(tp), otelgrpc.WithPropagators(propagation.TraceContext{}))))
	if err != nil {
		return nil, err
	}
	return &GRPCClient{conn: conn, client: pb.NewPushServiceClient(conn), timeout: timeout, logger: logger, duration: duration}, nil
}

func (c *GRPCClient) RequestPosition(ctx context.Context, tripID, driverID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	start := time.Now()
	_, err := c.client.SendPush(ctx, &pb.SendPushRequest{RequestId: uuid.NewString(), RecipientId: driverID.String(), Kind: pb.PushKind_PUSH_KIND_REQUEST_POSITION, Data: map[string]string{"trip_id": tripID.String()}})
	c.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attribute.String("rpc.method", "SendPush"), attribute.String("rpc.grpc.status_code", status.Code(err).String())))
	if err != nil {
		c.logger.WarnContext(ctx, "push gRPC failed", "code", status.Code(err).String(), "error", err)
	}
	return err
}
func (c *GRPCClient) Close() { _ = c.conn.Close() }
