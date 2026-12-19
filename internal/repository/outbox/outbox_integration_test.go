//go:build integration

package outbox_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/trace"

	"github.com/npapaHAHA/tripgo/internal/domain/event"
	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	"github.com/npapaHAHA/tripgo/internal/infra/kafka"
	"github.com/npapaHAHA/tripgo/internal/infra/postgres/transaction"
	"github.com/npapaHAHA/tripgo/internal/infra/resilience"
	"github.com/npapaHAHA/tripgo/internal/infra/telemetry"
	"github.com/npapaHAHA/tripgo/internal/model"
	outboxrepo "github.com/npapaHAHA/tripgo/internal/repository/outbox"
	triprepo "github.com/npapaHAHA/tripgo/internal/repository/trip"
	"github.com/npapaHAHA/tripgo/internal/usecase/trip/create"
	"github.com/npapaHAHA/tripgo/internal/usecase/trip/finish"
	"github.com/npapaHAHA/tripgo/internal/worker/outbox"
)

func TestOutboxTransactionAndParallelPublishers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	require.NoError(t, err)
	defer pool.Close()
	tel, err := telemetry.New(ctx, trace.NewTracerProvider(), metric.NewMeterProvider())
	require.NoError(t, err)
	defer func() { require.NoError(t, tel.Shutdown(context.WithoutCancel(ctx))) }()
	repo, events, tx := triprepo.NewTripRepository(pool), outboxrepo.New(pool), transaction.New(pool)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	driver, user := uuid.New(), uuid.New()
	now := time.Now().UTC().Truncate(time.Microsecond)
	input := model.CreateTripInput{DriverID: driver, UserID: user, Price: 100, StartPoint: trip.Coordinates{Latitude: 1, Longitude: 2}, EndPoint: trip.Coordinates{Latitude: 3, Longitude: 4}}
	created, err := create.New(repo, tx, 3*time.Second, logger, tel, uuid.New, func() time.Time { return now.Add(-time.Hour) }).Execute(ctx, input)
	require.NoError(t, err)
	id := uuid.New()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_, err := pool.Exec(cleanup, "DELETE FROM outbox_events WHERE id=$1 OR aggregate_id=$2", id, created.ID)
		require.NoError(t, err)
		_, err = pool.Exec(cleanup, "DELETE FROM trips WHERE id=$1", created.ID)
		require.NoError(t, err)
	}()
	// Force the insert to fail after the trip update, then check the rollback.
	require.NoError(t, events.Save(ctx, event.Outbox{ID: id, TripID: uuid.New(), EventType: "trip.completed", Payload: []byte("{}"), CreatedAt: now}))
	complete := finish.WithOutbox(finish.New(repo, tx, 3*time.Second, logger, tel, func() time.Time { return now }), events, func() uuid.UUID { return id })
	_, err = complete.Execute(ctx, created.ID)
	require.Error(t, err)
	stored, err := repo.GetByID(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, trip.StatusActive, stored.Status)
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM trip_status_history WHERE trip_id=$1", created.ID).Scan(&count))
	require.Equal(t, 1, count)
	_, err = pool.Exec(ctx, "DELETE FROM outbox_events WHERE id=$1", id)
	require.NoError(t, err)
	_, err = complete.Execute(ctx, created.ID)
	require.NoError(t, err)
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM outbox_events WHERE aggregate_id=$1 AND published_at IS NULL", created.ID).Scan(&count))
	require.Equal(t, 1, count)
	_, err = complete.Execute(ctx, created.ID)
	require.ErrorIs(t, err, trip.ErrTripCompleted)
	// Independent publishers use the same row locks and a real Kafka topic.
	topic := "tripgo-outbox-" + uuid.NewString()
	brokers := strings.Split(os.Getenv("BROKER_BROKERS"), ",")
	admin, err := kgo.NewClient(kgo.SeedBrokers(brokers...))
	require.NoError(t, err)
	defer admin.Close()
	request := kmsg.NewPtrCreateTopicsRequest()
	entry := kmsg.NewCreateTopicsRequestTopic()
	entry.Topic = topic
	entry.NumPartitions = 1
	entry.ReplicationFactor = 1
	request.Topics = []kmsg.CreateTopicsRequestTopic{entry}
	response, err := request.RequestWith(ctx, admin)
	require.NoError(t, err)
	require.Zero(t, response.Topics[0].ErrorCode)
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		request := kmsg.NewPtrDeleteTopicsRequest()
		request.TopicNames = []string{topic}
		request.Topics = []kmsg.DeleteTopicsRequestTopic{{Topic: &topic}}
		_, _ = request.RequestWith(cleanup, admin)
	}()
	retry := resilience.NewRetry(resilience.RetryConfig{MaxAttempts: 1, Initial: time.Millisecond, Max: time.Second, Multiplier: 2}, tel)
	client, err := kafka.New(kafka.Config{Brokers: brokers, Group: uuid.NewString(), CommandsTopic: "trip.commands.v1", Timeout: 3 * time.Second, QueryTimeout: 3 * time.Second, Workers: 1}, nil, tel, logger, tel.Tracer, retry)
	require.NoError(t, err)
	defer func() { require.NoError(t, client.Shutdown(context.WithoutCancel(ctx))) }()
	sender := kafka.NewOutboxPublisher(client, topic, tel.Tracer)
	cfg := outbox.Config{Interval: time.Second, QueryTimeout: 3 * time.Second, PublishTimeout: 3 * time.Second, BatchSize: 10}
	first := outbox.New(cfg, events, tx, sender, retry, tel, logger, time.Now)
	second := outbox.New(cfg, events, tx, sender, retry, tel, logger, time.Now)
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, worker := range []*outbox.Worker{first, second} {
		wg.Go(func() { <-start; results <- worker.ProcessBatch(ctx) })
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM outbox_events WHERE id=$1 AND published_at IS NOT NULL", id).Scan(&count))
	require.Equal(t, 1, count)
	offsets := kmsg.NewPtrListOffsetsRequest()
	offsets.ReplicaID = -1
	offsets.Topics = []kmsg.ListOffsetsRequestTopic{{Topic: topic, Partitions: []kmsg.ListOffsetsRequestTopicPartition{{Partition: 0, Timestamp: -1, CurrentLeaderEpoch: -1}}}}
	ends, err := offsets.RequestWith(ctx, admin)
	require.NoError(t, err)
	require.Zero(t, ends.Topics[0].Partitions[0].ErrorCode)
	require.EqualValues(t, 1, ends.Topics[0].Partitions[0].Offset)
	reader, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.ConsumeTopics(topic), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	require.NoError(t, err)
	defer reader.Close()
	records := reader.PollRecords(ctx, 1).Records()
	require.Len(t, records, 1)
	require.Equal(t, created.ID.String(), string(records[0].Key))
	var completed event.Completed
	require.NoError(t, json.Unmarshal(records[0].Value, &completed))
	require.Equal(t, id, completed.EventID)
	require.Equal(t, created.ID, completed.TripID)
}
