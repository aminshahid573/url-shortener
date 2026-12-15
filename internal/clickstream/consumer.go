package clickstream

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/attribute"

	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/tracing"
)

type ConsumerConfig struct {
	Stream string
	Group  string
	// Name identifies this replica within the group. It must be unique and
	// stable for the life of the process.
	Name      string
	BatchSize int64
	// Block is how long a read waits for new entries. It also bounds how
	// long shutdown waits for a read in progress.
	Block time.Duration
	// ClaimIdle is how long an entry may stay unacknowledged before another
	// consumer takes it over.
	ClaimIdle     time.Duration
	ClaimInterval time.Duration
	WriteTimeout  time.Duration
}

func (c ConsumerConfig) withDefaults() ConsumerConfig {
	if c.Stream == "" {
		c.Stream = DefaultStream
	}
	if c.Group == "" {
		c.Group = DefaultGroup
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 500
	}
	if c.Block <= 0 {
		c.Block = 2 * time.Second
	}
	if c.ClaimIdle <= 0 {
		c.ClaimIdle = 30 * time.Second
	}
	if c.ClaimInterval <= 0 {
		c.ClaimInterval = 10 * time.Second
	}
	if c.WriteTimeout <= 0 {
		c.WriteTimeout = 10 * time.Second
	}
	return c
}

// Consumer reads clicks from the stream and saves them in batches.
type Consumer struct {
	rdb    redis.UniversalClient
	store  analytics.Store
	cfg    ConsumerConfig
	logger *slog.Logger
}

func NewConsumer(rdb redis.UniversalClient, store analytics.Store, cfg ConsumerConfig, logger *slog.Logger) (*Consumer, error) {
	cfg = cfg.withDefaults()
	if cfg.Name == "" {
		return nil, errors.New("consumer name is required")
	}
	return &Consumer{rdb: rdb, store: store, cfg: cfg, logger: logger}, nil
}

// DeadLetterStream receives entries that cannot be decoded.
func (c *Consumer) DeadLetterStream() string {
	return c.cfg.Stream + ":dead"
}

// Run consumes until ctx is cancelled. A batch already being written when
// ctx is cancelled is finished and acknowledged first.
func (c *Consumer) Run(ctx context.Context) error {
	if err := c.ensureGroup(ctx); err != nil {
		return err
	}

	backoff := newBackoff(100*time.Millisecond, 5*time.Second)
	lastClaim := time.Time{}

	for ctx.Err() == nil {
		if time.Since(lastClaim) >= c.cfg.ClaimInterval {
			if err := c.claimStale(ctx); err != nil && ctx.Err() == nil {
				c.logger.Warn("claim stale clicks", "err", err)
			}
			if err := c.pruneConsumers(ctx); err != nil && ctx.Err() == nil {
				c.logger.Warn("prune consumers", "err", err)
			}
			lastClaim = time.Now()
		}

		streams, err := c.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    c.cfg.Group,
			Consumer: c.cfg.Name,
			Streams:  []string{c.cfg.Stream, ">"},
			Count:    c.cfg.BatchSize,
			Block:    c.cfg.Block,
		}).Result()
		switch {
		case errors.Is(err, redis.Nil):
			backoff.reset()
			continue
		case ctx.Err() != nil:
			return nil
		case isNoGroup(err):
			// The stream or group was deleted, for example by FLUSHALL.
			if err := c.ensureGroup(ctx); err != nil {
				c.logger.Warn("recreate consumer group", "err", err)
				backoff.wait(ctx)
			}
			continue
		case err != nil:
			c.logger.Warn("read click stream", "err", err)
			backoff.wait(ctx)
			continue
		}

		for _, s := range streams {
			if err := c.process(s.Messages); err != nil {
				c.logger.Warn("store clicks, will retry", "count", len(s.Messages), "err", err)
				backoff.wait(ctx)
				continue
			}
			backoff.reset()
		}
	}
	return nil
}

func (c *Consumer) ensureGroup(ctx context.Context) error {
	// Starting at 0 means entries added before the group existed are kept.
	err := c.rdb.XGroupCreateMkStream(ctx, c.cfg.Stream, c.cfg.Group, "0").Err()
	if err != nil && !strings.HasPrefix(err.Error(), "BUSYGROUP") {
		return fmt.Errorf("create consumer group: %w", err)
	}
	return nil
}

// claimStale takes over entries that another consumer (or this one, before a
// failed write) received but never acknowledged.
func (c *Consumer) claimStale(ctx context.Context) error {
	start := "0-0"
	for {
		msgs, next, err := c.rdb.XAutoClaim(ctx, &redis.XAutoClaimArgs{
			Stream:   c.cfg.Stream,
			Group:    c.cfg.Group,
			Consumer: c.cfg.Name,
			MinIdle:  c.cfg.ClaimIdle,
			Start:    start,
			Count:    c.cfg.BatchSize,
		}).Result()
		if err != nil {
			return err
		}
		if len(msgs) > 0 {
			c.logger.Info("claimed stale clicks", "count", len(msgs))
			if err := c.process(msgs); err != nil {
				return err
			}
		}
		if next == "0-0" || len(msgs) == 0 {
			return nil
		}
		start = next
	}
}

// consumerRetention is how long a consumer with nothing pending may stay
// silent before it is removed from the group.
const consumerRetention = time.Hour

// pruneConsumers removes consumers left behind by replicas that are gone.
// Each process registers under a new name, so without this the group would
// collect one entry per restart. Consumers with pending entries are kept
// until those entries have been claimed by someone else.
func (c *Consumer) pruneConsumers(ctx context.Context) error {
	consumers, err := c.rdb.XInfoConsumers(ctx, c.cfg.Stream, c.cfg.Group).Result()
	if err != nil {
		return err
	}
	for _, info := range consumers {
		if info.Name == c.cfg.Name || info.Pending > 0 || info.Idle < consumerRetention {
			continue
		}
		if err := c.rdb.XGroupDelConsumer(ctx, c.cfg.Stream, c.cfg.Group, info.Name).Err(); err != nil {
			return err
		}
		c.logger.Info("removed idle consumer", "consumer", info.Name)
	}
	return nil
}

// process stores a batch and acknowledges it. Entries are acknowledged only
// after the store succeeds, so a crash in between causes redelivery, which
// the store's deduplication absorbs.
func (c *Consumer) process(msgs []redis.XMessage) error {
	if len(msgs) == 0 {
		return nil
	}

	// Writes are detached from the run context so shutdown does not abandon
	// a batch halfway.
	ctx, cancel := context.WithTimeout(context.Background(), c.cfg.WriteTimeout)
	defer cancel()

	ctx, span := tracing.Start(ctx, "clickstream.process", attribute.Int("clicks.batch_size", len(msgs)))
	defer span.End()
	err := c.processBatch(ctx, msgs)
	tracing.RecordError(span, err)
	return err
}

func (c *Consumer) processBatch(ctx context.Context, msgs []redis.XMessage) error {

	clicks := make([]analytics.Click, 0, len(msgs))
	ids := make([]string, 0, len(msgs))
	var poison []redis.XMessage
	for _, m := range msgs {
		click, err := decode(m.ID, m.Values)
		if err != nil {
			poison = append(poison, m)
			continue
		}
		clicks = append(clicks, click)
		ids = append(ids, m.ID)
	}

	if len(poison) > 0 {
		if err := c.deadLetter(ctx, poison); err != nil {
			return err
		}
	}
	if len(clicks) > 0 {
		if err := c.store.SaveClicks(ctx, clicks); err != nil {
			return err
		}
	}
	return c.ack(ctx, ids)
}

func (c *Consumer) ack(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	// Deleting acknowledged entries keeps the stream short; MaxLen on the
	// producer side is only a safety net.
	_, err := c.rdb.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.XAck(ctx, c.cfg.Stream, c.cfg.Group, ids...)
		pipe.XDel(ctx, c.cfg.Stream, ids...)
		return nil
	})
	if err != nil {
		return fmt.Errorf("acknowledge clicks: %w", err)
	}
	return nil
}

func (c *Consumer) deadLetter(ctx context.Context, msgs []redis.XMessage) error {
	ids := make([]string, len(msgs))
	_, err := c.rdb.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		for i, m := range msgs {
			ids[i] = m.ID
			values := map[string]any{"original_id": m.ID}
			for k, v := range m.Values {
				values[k] = v
			}
			pipe.XAdd(ctx, &redis.XAddArgs{Stream: c.DeadLetterStream(), MaxLen: 100_000, Approx: true, Values: values})
		}
		pipe.XAck(ctx, c.cfg.Stream, c.cfg.Group, ids...)
		pipe.XDel(ctx, c.cfg.Stream, ids...)
		return nil
	})
	if err != nil {
		return fmt.Errorf("dead-letter malformed clicks: %w", err)
	}
	c.logger.Warn("moved malformed clicks to dead-letter stream", "count", len(msgs), "stream", c.DeadLetterStream())
	return nil
}

// Lag reports how many entries are waiting in the stream and how many have
// been delivered but not yet acknowledged.
func (c *Consumer) Lag(ctx context.Context) (length, pending int64, err error) {
	length, err = c.rdb.XLen(ctx, c.cfg.Stream).Result()
	if err != nil {
		return 0, 0, err
	}
	p, err := c.rdb.XPending(ctx, c.cfg.Stream, c.cfg.Group).Result()
	if isNoGroup(err) {
		return length, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	return length, p.Count, nil
}

func isNoGroup(err error) bool {
	return err != nil && strings.HasPrefix(err.Error(), "NOGROUP")
}

type backoff struct {
	min, max, cur time.Duration
}

func newBackoff(minDelay, maxDelay time.Duration) *backoff {
	return &backoff{min: minDelay, max: maxDelay, cur: minDelay}
}

func (b *backoff) wait(ctx context.Context) {
	t := time.NewTimer(b.cur)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
	b.cur = min(b.cur*2, b.max)
}

func (b *backoff) reset() { b.cur = b.min }
