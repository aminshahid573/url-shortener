package clickstream

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/breaker"
)

type ProducerConfig struct {
	Stream string
	// MaxLen caps the stream so a long consumer outage cannot exhaust Redis
	// memory. Trimming is approximate, which is much cheaper.
	MaxLen     int64
	BufferSize int
	BatchSize  int
	// Linger is the longest a click waits in memory before being sent.
	Linger time.Duration
}

func (c ProducerConfig) withDefaults() ProducerConfig {
	if c.Stream == "" {
		c.Stream = DefaultStream
	}
	if c.MaxLen <= 0 {
		c.MaxLen = 1_000_000
	}
	if c.BufferSize <= 0 {
		c.BufferSize = 10_000
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 256
	}
	if c.Linger <= 0 {
		c.Linger = 20 * time.Millisecond
	}
	return c
}

// Producer appends clicks to the stream. Record never blocks: clicks are
// buffered and sent in pipelined batches. If Redis cannot take a batch, it
// is written straight to the fallback store instead of being lost.
type Producer struct {
	rdb      redis.UniversalClient
	fallback analytics.Store
	cfg      ProducerConfig
	logger   *slog.Logger

	mu     sync.RWMutex
	closed bool
	ch     chan analytics.Click
	done   chan struct{}

	dropped   atomic.Int64
	bots      atomic.Int64
	fallbacks atomic.Int64
}

func NewProducer(rdb redis.UniversalClient, fallback analytics.Store, cfg ProducerConfig, logger *slog.Logger) *Producer {
	cfg = cfg.withDefaults()
	p := &Producer{
		rdb:      rdb,
		fallback: fallback,
		cfg:      cfg,
		logger:   logger,
		ch:       make(chan analytics.Click, cfg.BufferSize),
		done:     make(chan struct{}),
	}
	go p.run()
	return p
}

func (p *Producer) Record(c analytics.Click) {
	if c.Bot {
		p.bots.Add(1)
		return
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		p.dropped.Add(1)
		return
	}
	select {
	case p.ch <- c:
	default:
		p.dropped.Add(1)
	}
}

func (p *Producer) Dropped() int64   { return p.dropped.Load() }
func (p *Producer) Bots() int64      { return p.bots.Load() }
func (p *Producer) Fallbacks() int64 { return p.fallbacks.Load() }

// Close stops accepting clicks and sends what is buffered.
func (p *Producer) Close(ctx context.Context) error {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.ch)
	}
	p.mu.Unlock()

	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Producer) run() {
	defer close(p.done)

	timer := time.NewTimer(p.cfg.Linger)
	defer timer.Stop()
	batch := make([]analytics.Click, 0, p.cfg.BatchSize)

	for {
		select {
		case c, ok := <-p.ch:
			if !ok {
				p.send(batch)
				return
			}
			batch = append(batch, c)
			if len(batch) >= p.cfg.BatchSize {
				p.send(batch)
				batch = batch[:0]
			}
		case <-timer.C:
			p.send(batch)
			batch = batch[:0]
			timer.Reset(p.cfg.Linger)
		}
	}
}

func (p *Producer) send(batch []analytics.Click) {
	if len(batch) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Each click gets its ID before it leaves the process. The same ID is used
	// whether the click goes through the stream or the fallback path, so even
	// a pipeline that fails halfway cannot count a click twice.
	for i := range batch {
		if batch[i].ID == "" {
			batch[i].ID = newEventID()
		}
	}

	_, err := p.rdb.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, c := range batch {
			pipe.XAdd(ctx, &redis.XAddArgs{
				Stream: p.cfg.Stream,
				MaxLen: p.cfg.MaxLen,
				Approx: true,
				Values: encode(c),
			})
		}
		return nil
	})
	if err == nil {
		return
	}

	level := slog.LevelWarn
	if errors.Is(err, breaker.ErrOpen) {
		level = slog.LevelDebug
	}
	p.logger.Log(ctx, level, "click stream unavailable, writing directly", "count", len(batch), "err", err)
	p.fallbacks.Add(int64(len(batch)))
	if err := p.fallback.SaveClicks(ctx, batch); err != nil {
		p.logger.Error("save clicks directly", "count", len(batch), "err", err)
	}
}
