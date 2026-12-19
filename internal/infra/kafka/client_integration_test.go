//go:build integration

package kafka_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/exaring/otelpgx"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/npapaHAHA/tripgo/internal/consumer/tripcommands"
	"github.com/npapaHAHA/tripgo/internal/infra/kafka"
	"github.com/npapaHAHA/tripgo/internal/infra/postgres/transaction"
	"github.com/npapaHAHA/tripgo/internal/infra/resilience"
	repository "github.com/npapaHAHA/tripgo/internal/repository/trip"
	"github.com/npapaHAHA/tripgo/internal/usecase/trip/create"
)

type integrationMetrics struct{ results chan string }

func (m integrationMetrics) CommandConsumed(_ context.Context, result string)     { m.results <- result }
func (integrationMetrics) PublishDuration(context.Context, string, time.Duration) {}
func (integrationMetrics) Retry(context.Context, string, string)                  {}
func (integrationMetrics) Limit(context.Context, string, string)                  {}
func (integrationMetrics) BreakerState(context.Context, string)                   {}
func (integrationMetrics) ConsumerLag(int64)                                      {}
func (integrationMetrics) TripCreated(context.Context)                            {}

func TestCommandThroughBroker(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer func() { require.NoError(t, provider.Shutdown(context.WithoutCancel(ctx))) }()
	config, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	require.NoError(t, err)
	config.ConnConfig.Tracer = otelpgx.NewTracer(otelpgx.WithTracerProvider(provider))
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	defer pool.Close()
	repo := repository.NewTripRepository(pool)
	tx := transaction.New(pool)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	stats := integrationMetrics{results: make(chan string, 10)}
	createUC := create.New(repo, tx, 3*time.Second, logger, stats, uuid.New, time.Now)
	brokers := strings.Split(os.Getenv("BROKER_BROKERS"), ",")
	group := "tripgo-integration-" + uuid.NewString()
	admin, err := kgo.NewClient(kgo.SeedBrokers(brokers...))
	require.NoError(t, err)
	defer admin.Close()
	commandTopic, dlqTopic := group+"-commands", group+"-dlq"
	request := kmsg.NewPtrCreateTopicsRequest()
	for _, topic := range []string{commandTopic, dlqTopic} {
		entry := kmsg.NewCreateTopicsRequestTopic()
		entry.Topic = topic
		entry.NumPartitions = 2
		entry.ReplicationFactor = 1
		request.Topics = append(request.Topics, entry)
	}
	created, err := request.RequestWith(ctx, admin)
	require.NoError(t, err)
	for _, entry := range created.Topics {
		require.Zero(t, entry.ErrorCode)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		request := kmsg.NewPtrDeleteTopicsRequest()
		request.TopicNames = []string{commandTopic, dlqTopic}
		for _, topic := range request.TopicNames {
			request.Topics = append(request.Topics, kmsg.DeleteTopicsRequestTopic{Topic: &topic})
		}
		_, _ = request.RequestWith(cleanup, admin)
	}()
	cfg := kafka.Config{Brokers: brokers, Group: group, CommandsTopic: commandTopic, DLQTopic: dlqTopic, Timeout: 5 * time.Second, QueryTimeout: 3 * time.Second, Workers: 2}
	client, err := kafka.New(cfg, tripcommands.New(createUC, repo, tx), stats, logger, provider.Tracer("test"), resilience.NewRetry(resilience.RetryConfig{MaxAttempts: 1}, stats))
	require.NoError(t, err)
	client.Start(ctx)
	defer func() {
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		require.NoError(t, client.Shutdown(stop))
	}()
	id, driver, user := uuid.New(), uuid.New(), uuid.New()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_, err := pool.Exec(cleanup, "DELETE FROM trips WHERE driver_id=$1", driver)
		require.NoError(t, err)
	}()
	body, err := json.Marshal(map[string]any{"command_id": id, "driver_id": driver, "user_id": user, "price": 100, "start_point": map[string]int{"latitude": 1, "longitude": 2}, "end_point": map[string]int{"latitude": 3, "longitude": 4}, "issued_at": time.Now().UTC()})
	require.NoError(t, err)
	publishCtx, publishSpan := provider.Tracer("test").Start(ctx, "publish", trace.WithSpanKind(trace.SpanKindProducer))
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(publishCtx, carrier)
	record := func(value []byte) *kgo.Record {
		return &kgo.Record{Topic: cfg.CommandsTopic, Key: []byte(driver.String()), Value: value, Headers: []kgo.RecordHeader{{Key: "traceparent", Value: []byte(carrier.Get("traceparent"))}}}
	}
	await := func(want string) {
		t.Helper()
		select {
		case got := <-stats.results:
			require.Equal(t, want, got)
		case <-ctx.Done():
			t.Fatal("command processing timed out")
		}
	}
	require.NoError(t, client.Send(ctx, record(body)))
	await("ok")
	publishSpan.End()
	require.NoError(t, client.Send(ctx, record(body)))
	await("duplicate")
	require.NoError(t, client.Send(ctx, record([]byte("broken"))))
	await("dlq")
	require.NoError(t, client.Send(ctx, record(body)))
	await("duplicate")
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM trips WHERE driver_id=$1", driver).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM processed_commands WHERE command_id=$1", id).Scan(&count))
	require.Equal(t, 1, count)
	var consumed, db bool
	for _, span := range recorder.Ended() {
		if span.Name() == "consume" {
			require.Equal(t, publishSpan.SpanContext().TraceID(), span.SpanContext().TraceID())
			require.Equal(t, publishSpan.SpanContext().SpanID(), span.Parent().SpanID())
			consumed = true
		}
		if strings.Contains(span.InstrumentationScope().Name, "otelpgx") && span.SpanContext().TraceID() == publishSpan.SpanContext().TraceID() {
			db = true
		}
	}
	require.True(t, consumed, "consumer must continue publish trace")
	require.True(t, db, "database must be in the same trace")
}
