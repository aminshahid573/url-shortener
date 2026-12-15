// Package ratelimit implements request rate limiting keyed by client.
package ratelimit

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"
)

type Decision struct {
	Allowed   bool
	Limit     int
	Remaining int
	// RetryAfter is how long the caller should wait before the request would
	// be allowed. It is zero when the request was allowed, and negative when
	// the cost is larger than the whole quota, so waiting will not help.
	RetryAfter time.Duration
	// Reset is how long until the bucket is full again.
	Reset time.Duration
}

// Limiter decides whether key may spend cost units of its quota now. Most
// requests cost 1; a batch request costs one unit per item.
type Limiter interface {
	Allow(ctx context.Context, key string, cost int) (Decision, error)
}

type bucket struct {
	tokens   float64
	lastSeen time.Time
}

// Memory is a token bucket limiter kept in process memory. Each key may burst
// up to limit requests, and tokens refill evenly over window.
//
// It is suitable for a single instance. Use a shared store when running replicas.
type Memory struct {
	limit  int
	rate   float64 // tokens per second
	window time.Duration
	now    func() time.Time

	mu      sync.Mutex
	buckets map[string]*bucket

	stop     chan struct{}
	stopOnce sync.Once
}

func NewMemory(limit int, window time.Duration) (*Memory, error) {
	return newMemory(limit, window, time.Now, window)
}

func newMemory(limit int, window time.Duration, now func() time.Time, sweepEvery time.Duration) (*Memory, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("limit must be positive, got %d", limit)
	}
	if window <= 0 {
		return nil, fmt.Errorf("window must be positive, got %s", window)
	}

	m := &Memory{
		limit:   limit,
		rate:    float64(limit) / window.Seconds(),
		window:  window,
		now:     now,
		buckets: make(map[string]*bucket),
		stop:    make(chan struct{}),
	}
	go m.sweepLoop(sweepEvery)
	return m, nil
}

func (m *Memory) Allow(_ context.Context, key string, cost int) (Decision, error) {
	if cost < 1 {
		return Decision{}, fmt.Errorf("cost must be positive, got %d", cost)
	}
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	b, ok := m.buckets[key]
	if !ok {
		b = &bucket{tokens: float64(m.limit), lastSeen: now}
		m.buckets[key] = b
	}

	elapsed := now.Sub(b.lastSeen).Seconds()
	if elapsed > 0 {
		b.tokens = math.Min(float64(m.limit), b.tokens+elapsed*m.rate)
	}
	b.lastSeen = now

	d := Decision{Limit: m.limit}
	need := float64(cost)
	switch {
	case cost > m.limit:
		// Can never succeed, however long the caller waits.
		d.RetryAfter = -1
	case b.tokens >= need:
		b.tokens -= need
		d.Allowed = true
	default:
		d.RetryAfter = m.secondsToDuration((need - b.tokens) / m.rate)
	}
	d.Remaining = int(math.Floor(b.tokens))
	d.Reset = m.secondsToDuration((float64(m.limit) - b.tokens) / m.rate)
	return d, nil
}

func (m *Memory) secondsToDuration(s float64) time.Duration {
	return time.Duration(math.Ceil(s * float64(time.Second)))
}

// Close stops the background cleanup goroutine.
func (m *Memory) Close() {
	m.stopOnce.Do(func() { close(m.stop) })
}

func (m *Memory) sweepLoop(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-t.C:
			m.sweep()
		}
	}
}

// sweep drops buckets that have refilled completely, since they are
// indistinguishable from a fresh bucket.
func (m *Memory) sweep() {
	cutoff := m.now().Add(-m.window)

	m.mu.Lock()
	defer m.mu.Unlock()
	for key, b := range m.buckets {
		if b.lastSeen.Before(cutoff) {
			delete(m.buckets, key)
		}
	}
}

func (m *Memory) size() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.buckets)
}
