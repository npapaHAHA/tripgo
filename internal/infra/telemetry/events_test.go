package telemetry_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/npapaHAHA/tripgo/internal/infra/telemetry"
)

func TestPublishDuration(t *testing.T) {
	ctx := context.Background()
	reader := sdkmetric.NewManualReader()
	value, err := telemetry.New(ctx, sdktrace.NewTracerProvider(), sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	require.NoError(t, err)
	defer func() { require.NoError(t, value.Shutdown(ctx)) }()
	value.PublishDuration(ctx, "events", 250*time.Millisecond)
	var data metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(ctx, &data))
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name == "messaging.publish.duration" {
				h, ok := m.Data.(metricdata.Histogram[float64])
				require.True(t, ok)
				require.Len(t, h.DataPoints, 1)
				require.EqualValues(t, 1, h.DataPoints[0].Count)
				require.InDelta(t, 0.25, h.DataPoints[0].Sum, 0.000001)
				topic, ok := h.DataPoints[0].Attributes.Value(attribute.Key("messaging.destination.name"))
				require.True(t, ok)
				require.Equal(t, "events", topic.AsString())
				return
			}
		}
	}
	t.Fatal("publish histogram missing")
}
