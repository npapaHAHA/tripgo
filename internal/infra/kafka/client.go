package kafka

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/trace"

	"github.com/npapaHAHA/tripgo/internal/infra/resilience"
)

type Config struct {
	Brokers                        []string
	Group, CommandsTopic, DLQTopic string
	Timeout                        time.Duration
	QueryTimeout                   time.Duration
	Workers                        int
}
type handler interface {
	Handle(context.Context, []byte, []byte) (string, error)
}
type metrics interface {
	CommandConsumed(context.Context, string)
	ConsumerLag(int64)
	PublishDuration(context.Context, string, time.Duration)
}
type Client struct {
	producer, consumer *kgo.Client
	cfg                Config
	retry              *resilience.Retry
	handler            handler
	metrics            metrics
	logger             *slog.Logger
	tracer             trace.Tracer
	cancel             context.CancelFunc
	stopWork           context.CancelFunc
	workCtx            context.Context
	done               chan struct{}
	lagMu              sync.Mutex
	lag                map[int32]int64
}

func New(cfg Config, handler handler, metrics metrics, logger *slog.Logger, tracer trace.Tracer, retry *resilience.Retry) (*Client, error) {
	producer, err := kgo.NewClient(kgo.SeedBrokers(cfg.Brokers...), kgo.DisableIdempotentWrite(), kgo.RecordRetries(0), kgo.ProduceRequestTimeout(cfg.Timeout))
	if err != nil {
		return nil, err
	}
	consumer, err := kgo.NewClient(kgo.SeedBrokers(cfg.Brokers...), kgo.ConsumerGroup(cfg.Group), kgo.ConsumeTopics(cfg.CommandsTopic), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()), kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll())
	if err != nil {
		producer.Close()
		return nil, err
	}
	return &Client{producer: producer, consumer: consumer, cfg: cfg, retry: retry, handler: handler, metrics: metrics, logger: logger, tracer: tracer, done: make(chan struct{}), lag: make(map[int32]int64)}, nil
}

func (c *Client) Send(ctx context.Context, r *kgo.Record) error {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	start := time.Now()
	defer func() { c.metrics.PublishDuration(ctx, r.Topic, time.Since(start)) }()
	return c.retry.Do(ctx, "kafka", func(ctx context.Context) error { return c.producer.ProduceSync(ctx, r).FirstErr() })
}

func (c *Client) Start(ctx context.Context) {
	ctx, c.cancel = context.WithCancel(ctx)
	c.workCtx, c.stopWork = context.WithCancel(context.WithoutCancel(ctx))
	go c.run(ctx)
}

func (c *Client) run(ctx context.Context) {
	defer close(c.done)
	processor := NewProcessor(c.handler, c, c.consumer, c.metrics, c.logger, c.tracer, c.cfg, time.Now)
	for ctx.Err() == nil {
		fetches := c.consumer.PollRecords(ctx, 100)
		for _, err := range fetches.Errors() {
			if ctx.Err() == nil {
				c.logger.ErrorContext(ctx, "fetch commands failed", "error", err.Err)
			}
		}
		var wg sync.WaitGroup
		failed := make(chan *kgo.Record, fetches.NumRecords())
		limit := make(chan struct{}, c.cfg.Workers)
		fetches.EachPartition(func(p kgo.FetchTopicPartition) {
			if len(p.Records) == 0 {
				return
			}
			limit <- struct{}{}
			wg.Go(func() {
				defer func() { <-limit }()
				for _, r := range p.Records {
					if ctx.Err() != nil {
						break
					}
					c.setLag(p.Partition, max(0, p.HighWatermark-r.Offset))
					err := processor.Process(c.workCtx, r)
					if err != nil {
						c.logger.ErrorContext(ctx, "process command failed", "error", err)
						failed <- r
						break
					}
					c.setLag(p.Partition, max(0, p.HighWatermark-r.Offset-1))
				}
			})
		})
		wg.Wait()
		close(failed)
		// SetOffsets must not run while another partition is committing.
		for r := range failed {
			c.consumer.SetOffsets(map[string]map[int32]kgo.EpochOffset{
				r.Topic: {r.Partition: {Epoch: r.LeaderEpoch, Offset: r.Offset}},
			})
		}
		c.consumer.AllowRebalance()
	}
}

func (c *Client) Shutdown(ctx context.Context) error {
	defer c.producer.Close()
	if c.cancel != nil {
		c.cancel()
		select {
		case <-c.done:
		case <-ctx.Done():
			c.stopWork()
			<-c.done
			c.consumer.Close()
			return ctx.Err()
		}
	}
	c.consumer.Close()
	if c.stopWork != nil {
		c.stopWork()
	}
	return nil
}

func (c *Client) setLag(partition int32, lag int64) {
	c.lagMu.Lock()
	defer c.lagMu.Unlock()
	c.lag[partition] = lag
	var total int64
	for _, v := range c.lag {
		total += v
	}
	c.metrics.ConsumerLag(total)
}
