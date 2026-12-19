package container

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"

	"github.com/npapaHAHA/tripgo/internal/config"
	"github.com/npapaHAHA/tripgo/internal/consumer/tripcommands"
	"github.com/npapaHAHA/tripgo/internal/gateway/push"
	grpcapi "github.com/npapaHAHA/tripgo/internal/grpc"
	grpcAdd "github.com/npapaHAHA/tripgo/internal/grpc/trip/add"
	grpcCreate "github.com/npapaHAHA/tripgo/internal/grpc/trip/create"
	grpcFinish "github.com/npapaHAHA/tripgo/internal/grpc/trip/finish"
	grpcGet "github.com/npapaHAHA/tripgo/internal/grpc/trip/get"
	grpcList "github.com/npapaHAHA/tripgo/internal/grpc/trip/list"
	grpcWatch "github.com/npapaHAHA/tripgo/internal/grpc/trip/watch"
	httpapi "github.com/npapaHAHA/tripgo/internal/http"
	"github.com/npapaHAHA/tripgo/internal/http/middleware"
	createpositionhandler "github.com/npapaHAHA/tripgo/internal/http/position/create"
	listpositionshandler "github.com/npapaHAHA/tripgo/internal/http/position/list"
	createhandler "github.com/npapaHAHA/tripgo/internal/http/trip/create"
	finishhandler "github.com/npapaHAHA/tripgo/internal/http/trip/finish"
	gethandler "github.com/npapaHAHA/tripgo/internal/http/trip/get"
	"github.com/npapaHAHA/tripgo/internal/infra/kafka"
	"github.com/npapaHAHA/tripgo/internal/infra/postgres"
	"github.com/npapaHAHA/tripgo/internal/infra/postgres/transaction"
	"github.com/npapaHAHA/tripgo/internal/infra/resilience"
	"github.com/npapaHAHA/tripgo/internal/infra/telemetry"
	outboxrepo "github.com/npapaHAHA/tripgo/internal/repository/outbox"
	triprepo "github.com/npapaHAHA/tripgo/internal/repository/trip"
	createposition "github.com/npapaHAHA/tripgo/internal/usecase/position/create"
	listpositions "github.com/npapaHAHA/tripgo/internal/usecase/position/list"
	"github.com/npapaHAHA/tripgo/internal/usecase/position/watch"
	"github.com/npapaHAHA/tripgo/internal/usecase/trip/create"
	"github.com/npapaHAHA/tripgo/internal/usecase/trip/finish"
	"github.com/npapaHAHA/tripgo/internal/usecase/trip/get"
	outboxworker "github.com/npapaHAHA/tripgo/internal/worker/outbox"
	"github.com/npapaHAHA/tripgo/internal/worker/positions"
)

type Container struct {
	Server        *http.Server
	GRPC          *grpc.Server
	broker        *kafka.Client
	outbox        *outboxworker.Worker
	subscriptions *watch.Hub
	pool          *pgxpool.Pool
	telemetry     *telemetry.Telemetry
	logger        *slog.Logger
	positions     *positions.Pool
	push          *push.GRPCClient
}

func New(ctx context.Context, cfg config.Config, logger *slog.Logger) (_ *Container, resultErr error) {
	tel, err := telemetry.Setup(ctx, logger)
	if err != nil {
		return nil, fmt.Errorf("setup telemetry: %w", err)
	}
	app := &Container{telemetry: tel, logger: logger}
	defer func() {
		if resultErr != nil {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
			defer cancel()
			resultErr = errors.Join(resultErr, app.Close(cleanupCtx))
		}
	}()

	poolCfg, err := postgres.PoolConfig(cfg.Database, tel.TracerProvider, tel)
	if err != nil {
		return nil, err
	}
	connectCtx, cancel := context.WithTimeout(ctx, cfg.Database.ConnectTimeout)
	defer cancel()
	app.pool, err = pgxpool.NewWithConfig(connectCtx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("create database pool: %w", err)
	}
	if err := app.pool.Ping(connectCtx); err != nil {
		return nil, fmt.Errorf("ping database: %w", err)
	}

	repository := triprepo.NewTripRepository(app.pool)
	tx := transaction.New(app.pool)
	if err := tel.RegisterActiveTrips(func(ctx context.Context) (int64, error) {
		queryCtx, cancel := context.WithTimeout(ctx, cfg.Database.QueryTimeout)
		defer cancel()
		return repository.CountActive(queryCtx)
	}); err != nil {
		return nil, fmt.Errorf("register active trips metric: %w", err)
	}

	createUseCase := create.New(repository, tx, cfg.Database.QueryTimeout, logger, tel, uuid.New, time.Now)
	getUseCase := get.New(repository, cfg.Database.QueryTimeout, logger)
	finishUseCase := finish.New(repository, tx, cfg.Database.QueryTimeout, logger, tel, time.Now)
	events := outboxrepo.New(app.pool)
	finishUseCase = finish.WithOutbox(finishUseCase, events, uuid.New)
	retry := resilience.NewRetry(cfg.Resilience.Retry, tel)
	limiter := resilience.NewLimiter(cfg.Resilience.RPS, cfg.Resilience.Burst, tel, time.Now)
	breaker := resilience.NewBreaker(cfg.Resilience.Breaker, tel, time.Now)
	positionCfg := cfg.Positions
	app.push, err = push.NewGRPC(cfg.Messaging.PushAddr, cfg.Resilience.AttemptTimeout, logger, tel.TracerProvider, tel.Meter)
	if err != nil {
		return nil, err
	}
	app.positions = positions.New(positions.Config{
		CheckInterval: positionCfg.CheckInterval,
		StaleAfter:    positionCfg.StaleAfter,
		QueryTimeout:  cfg.Database.QueryTimeout,
		PushTimeout:   positionCfg.PushTimeout,
		Workers:       positionCfg.Workers,
		QueueSize:     positionCfg.QueueSize,
		BatchSize:     positionCfg.BatchSize,
	}, repository, push.WithResilience(app.push, retry, limiter, breaker, positionCfg.PushTimeout), tel, logger, tel.Tracer)
	createPositionUseCase := createposition.New(repository, tx, cfg.Database.QueryTimeout, logger, tel, app.positions, time.Now)
	listPositionsUseCase := listpositions.New(repository, cfg.Database.QueryTimeout, logger)
	commands := tripcommands.New(createUseCase, repository, tx)
	app.broker, err = kafka.New(kafka.Config{Brokers: cfg.Messaging.Brokers, Group: cfg.Messaging.Group, CommandsTopic: cfg.Messaging.CommandsTopic, DLQTopic: cfg.Messaging.DLQTopic, Timeout: cfg.Messaging.Timeout, QueryTimeout: cfg.Database.QueryTimeout, Workers: cfg.Messaging.Workers}, commands, tel, logger, tel.Tracer, retry)
	if err != nil {
		return nil, err
	}
	producer := kafka.NewOutboxPublisher(app.broker, cfg.Messaging.EventsTopic, tel.Tracer)
	app.outbox = outboxworker.New(outboxworker.Config{Interval: cfg.Resilience.OutboxInterval, QueryTimeout: cfg.Database.QueryTimeout, PublishTimeout: cfg.Messaging.Timeout, BatchSize: cfg.Resilience.OutboxBatch}, events, tx, producer, retry, tel, logger, time.Now)
	app.subscriptions = watch.New(cfg.Messaging.StreamBuffer)
	notifyingPositions := watch.WithPositions(createPositionUseCase, app.subscriptions)
	notifyingFinish := watch.WithFinish(finishUseCase, app.subscriptions)
	app.GRPC, err = grpcapi.New(grpcCreate.New(createUseCase), grpcGet.New(getUseCase), grpcFinish.New(notifyingFinish), grpcAdd.New(notifyingPositions), grpcList.New(listPositionsUseCase), grpcWatch.New(getUseCase, app.subscriptions), logger, tel.TracerProvider, tel.Meter)
	if err != nil {
		return nil, err
	}
	router := httpapi.NewRouter(
		createhandler.New(createUseCase), gethandler.New(getUseCase), finishhandler.New(notifyingFinish),
		createpositionhandler.New(notifyingPositions), listpositionshandler.New(listPositionsUseCase),
		app.pool, cfg.Database.QueryTimeout, logger,
	)
	handler, err := middleware.Wrap(router, logger, tel.TracerProvider, tel.Meter)
	if err != nil {
		return nil, fmt.Errorf("setup HTTP middleware: %w", err)
	}
	app.Server = &http.Server{
		Addr: cfg.HTTP.Addr, Handler: handler,
		ReadTimeout: cfg.HTTP.ReadTimeout, ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout,
		WriteTimeout: cfg.HTTP.WriteTimeout, IdleTimeout: cfg.HTTP.IdleTimeout,
	}
	return app, nil
}

func (c *Container) StartWorkers(ctx context.Context) {
	c.positions.Start(ctx)
	c.broker.Start(ctx)
	c.outbox.Start(ctx)
}

func (c *Container) Close(ctx context.Context) error {
	var err error
	if c.subscriptions != nil {
		c.subscriptions.Close()
	}
	if c.GRPC != nil {
		done := make(chan struct{})
		go func() { c.GRPC.GracefulStop(); close(done) }()
		select {
		case <-done:
		case <-ctx.Done():
			c.GRPC.Stop()
			<-done
		}
	}
	if c.outbox != nil {
		err = errors.Join(err, c.outbox.Shutdown(ctx))
	}
	if c.broker != nil {
		err = errors.Join(err, c.broker.Shutdown(ctx))
	}
	if c.positions != nil {
		if stopErr := c.positions.Shutdown(ctx); stopErr != nil {
			err = fmt.Errorf("stop position workers: %w", stopErr)
		}
	}
	if c.push != nil {
		c.push.Close()
	}
	if err := c.telemetry.Shutdown(ctx); err != nil {
		c.logger.WarnContext(ctx, "flush telemetry failed", "error", err)
	}
	err = errors.Join(err, ctx.Err())
	if c.pool != nil {
		closed := make(chan struct{})
		go func() {
			c.pool.Close()
			close(closed)
		}()
		select {
		case <-closed:
		case <-ctx.Done():
			return errors.Join(err, fmt.Errorf("close database pool: %w", ctx.Err()))
		}
	}
	return err
}
