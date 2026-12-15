package ratelimit

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newTestLimiter(t *testing.T, limit int, window time.Duration) (*Memory, *fakeClock) {
	t.Helper()
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	m, err := newMemory(limit, window, clock.Now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m, clock
}

func TestBurstThenDeny(t *testing.T) {
	m, _ := newTestLimiter(t, 3, time.Minute)
	ctx := context.Background()

	for i := range 3 {
		d, _ := m.Allow(ctx, "ip", 1)
		if !d.Allowed {
			t.Fatalf("request %d denied", i+1)
		}
		if d.Remaining != 2-i {
			t.Errorf("request %d remaining = %d, want %d", i+1, d.Remaining, 2-i)
		}
	}

	d, _ := m.Allow(ctx, "ip", 1)
	if d.Allowed {
		t.Fatal("4th request should be denied")
	}
	if d.RetryAfter != 20*time.Second {
		t.Errorf("RetryAfter = %v, want 20s", d.RetryAfter)
	}
	if d.Reset != time.Minute {
		t.Errorf("Reset = %v, want 1m", d.Reset)
	}
}

func TestRefill(t *testing.T) {
	m, clock := newTestLimiter(t, 2, 10*time.Second)
	ctx := context.Background()

	_, _ = m.Allow(ctx, "ip", 1)
	_, _ = m.Allow(ctx, "ip", 1)
	if d, _ := m.Allow(ctx, "ip", 1); d.Allowed {
		t.Fatal("expected deny when empty")
	}

	clock.Advance(5 * time.Second)
	if d, _ := m.Allow(ctx, "ip", 1); !d.Allowed {
		t.Fatal("expected one token after half the window")
	}
	if d, _ := m.Allow(ctx, "ip", 1); d.Allowed {
		t.Fatal("expected deny again")
	}

	clock.Advance(time.Hour)
	d, _ := m.Allow(ctx, "ip", 1)
	if !d.Allowed || d.Remaining != 1 {
		t.Fatalf("after long idle: %+v, tokens should cap at limit", d)
	}
}

func TestKeysAreIndependent(t *testing.T) {
	m, _ := newTestLimiter(t, 1, time.Minute)
	ctx := context.Background()

	if d, _ := m.Allow(ctx, "a", 1); !d.Allowed {
		t.Fatal("a denied")
	}
	if d, _ := m.Allow(ctx, "b", 1); !d.Allowed {
		t.Fatal("b denied")
	}
	if d, _ := m.Allow(ctx, "a", 1); d.Allowed {
		t.Fatal("a should be limited")
	}
}

func TestSweepRemovesIdleBuckets(t *testing.T) {
	m, clock := newTestLimiter(t, 1, time.Minute)
	ctx := context.Background()

	_, _ = m.Allow(ctx, "old", 1)
	clock.Advance(2 * time.Minute)
	_, _ = m.Allow(ctx, "new", 1)

	m.sweep()
	if got := m.size(); got != 1 {
		t.Fatalf("buckets after sweep = %d, want 1", got)
	}
}

func TestConcurrentAllow(t *testing.T) {
	m, _ := newTestLimiter(t, 100, time.Hour)
	ctx := context.Background()

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		allowed int
	)
	for range 300 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if d, _ := m.Allow(ctx, "ip", 1); d.Allowed {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if allowed != 100 {
		t.Fatalf("allowed = %d, want 100", allowed)
	}
}

func TestInvalidConfig(t *testing.T) {
	if _, err := NewMemory(0, time.Minute); err == nil {
		t.Error("expected error for zero limit")
	}
	if _, err := NewMemory(10, 0); err == nil {
		t.Error("expected error for zero window")
	}
}

func BenchmarkMemoryAllow(b *testing.B) {
	m, err := NewMemory(1_000_000, time.Second)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(m.Close)
	ctx := context.Background()

	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			i++
			_, _ = m.Allow(ctx, keys[i%len(keys)], 1)
		}
	})
}

var keys = func() []string {
	out := make([]string, 1024)
	for i := range out {
		out[i] = "ip:" + strconv.Itoa(i)
	}
	return out
}()

func TestCost(t *testing.T) {
	m, clock := newTestLimiter(t, 10, 10*time.Second)
	ctx := context.Background()

	if d, _ := m.Allow(ctx, "ip", 7); !d.Allowed || d.Remaining != 3 {
		t.Fatalf("cost 7: %+v", d)
	}
	d, _ := m.Allow(ctx, "ip", 5)
	if d.Allowed || d.RetryAfter != 2*time.Second {
		t.Fatalf("cost 5 with 3 left: %+v, want deny with 2s wait", d)
	}
	clock.Advance(2 * time.Second)
	if d, _ := m.Allow(ctx, "ip", 5); !d.Allowed {
		t.Fatalf("cost 5 after refill: %+v", d)
	}
	if d, _ := m.Allow(ctx, "other", 11); d.Allowed || d.RetryAfter >= 0 {
		t.Fatalf("cost above limit: %+v, want deny with negative RetryAfter", d)
	}
	if _, err := m.Allow(ctx, "ip", 0); err == nil {
		t.Fatal("cost 0 should be rejected")
	}
}
