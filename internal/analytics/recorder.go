package analytics

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

type RecorderConfig struct {
	BufferSize    int
	BatchSize     int
	FlushInterval time.Duration
	// WriteTimeout bounds a single batch write to the store.
	WriteTimeout time.Duration
}

func (c RecorderConfig) withDefaults() RecorderConfig {
	if c.BufferSize <= 0 {
		c.BufferSize = 10_000
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 500
	}
	if c.FlushInterval <= 0 {
		c.FlushInterval = 2 * time.Second
	}
	if c.WriteTimeout <= 0 {
		c.WriteTimeout = 5 * time.Second
	}
	return c
}

// Recorder collects clicks off the request path and writes them to the store
// in batches. When the buffer is full new clicks are dropped rather than
// slowing down redirects.
type Recorder struct {
	store  Store
	cfg    RecorderConfig
	logger *slog.Logger

	mu     sync.RWMutex
	closed bool
	ch     chan Click

	done    chan struct{}
	dropped atomic.Int64
	bots    atomic.Int64
}

func NewRecorder(store Store, cfg RecorderConfig, logger *slog.Logger) *Recorder {
	cfg = cfg.withDefaults()
	r := &Recorder{
		store:  store,
		cfg:    cfg,
		logger: logger,
		ch:     make(chan Click, cfg.BufferSize),
		done:   make(chan struct{}),
	}
	go r.run()
	return r
}

// Record queues a click without blocking. Bot clicks are only counted.
func (r *Recorder) Record(c Click) {
	if c.Bot {
		r.bots.Add(1)
		return
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	if r.closed {
		r.dropped.Add(1)
		return
	}
	select {
	case r.ch <- c:
	default:
		r.dropped.Add(1)
	}
}

// Bots returns how many clicks from crawlers and preview fetchers were ignored.
func (r *Recorder) Bots() int64 {
	return r.bots.Load()
}

// Dropped returns how many clicks were discarded because the buffer was full.
func (r *Recorder) Dropped() int64 {
	return r.dropped.Load()
}

// Close stops accepting clicks and flushes what is buffered. It returns early
// with ctx's error if flushing takes too long.
func (r *Recorder) Close(ctx context.Context) error {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.ch)
	}
	r.mu.Unlock()

	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Recorder) run() {
	defer close(r.done)

	ticker := time.NewTicker(r.cfg.FlushInterval)
	defer ticker.Stop()

	batch := make([]Click, 0, r.cfg.BatchSize)
	var reportedDrops int64

	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), r.cfg.WriteTimeout)
		defer cancel()
		if err := r.store.SaveClicks(ctx, batch); err != nil {
			r.logger.Error("save clicks", "count", len(batch), "err", err)
		}
		batch = batch[:0]
	}

	for {
		select {
		case c, ok := <-r.ch:
			if !ok {
				flush()
				return
			}
			batch = append(batch, c)
			if len(batch) >= r.cfg.BatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
			if d := r.dropped.Load(); d != reportedDrops {
				r.logger.Warn("click buffer full, clicks dropped", "total_dropped", d)
				reportedDrops = d
			}
		}
	}
}
