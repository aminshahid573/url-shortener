package ratelimit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func newRedisLimiters(t *testing.T, n, limit int, window time.Duration) []*Redis {
	t.Helper()
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("TEST_REDIS_URL not set")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	rdb := redis.NewClient(opts)

	var b [6]byte
	_, _ = rand.Read(b[:])
	prefix := "test:rl:" + hex.EncodeToString(b[:]) + ":"

	t.Cleanup(func() {
		keys, _ := rdb.Keys(context.Background(), prefix+"*").Result()
		if len(keys) > 0 {
			_ = rdb.Del(context.Background(), keys...).Err()
		}
		_ = rdb.Close()
	})

	out := make([]*Redis, n)
	for i := range out {
		l, err := NewRedis(rdb, limit, window, prefix)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = l
	}
	return out
}

func TestRedisBurstThenDeny(t *testing.T) {
	l := newRedisLimiters(t, 1, 3, time.Minute)[0]
	ctx := context.Background()

	for i := range 3 {
		d, err := l.Allow(ctx, "ip")
		if err != nil {
			t.Fatal(err)
		}
		if !d.Allowed || d.Remaining != 2-i {
			t.Fatalf("request %d: %+v", i+1, d)
		}
	}

	d, err := l.Allow(ctx, "ip")
	if err != nil {
		t.Fatal(err)
	}
	if d.Allowed {
		t.Fatal("4th request should be denied")
	}
	if d.RetryAfter <= 0 || d.RetryAfter > 20*time.Second {
		t.Errorf("RetryAfter = %v, want (0, 20s]", d.RetryAfter)
	}
	if d.Reset <= 40*time.Second || d.Reset > time.Minute {
		t.Errorf("Reset = %v, want close to 1m", d.Reset)
	}

	other, err := l.Allow(ctx, "other-ip")
	if err != nil || !other.Allowed {
		t.Fatalf("other key: %+v, %v", other, err)
	}
}

func TestRedisRefills(t *testing.T) {
	l := newRedisLimiters(t, 1, 2, 200*time.Millisecond)[0]
	ctx := context.Background()

	for range 2 {
		_, _ = l.Allow(ctx, "ip")
	}
	if d, _ := l.Allow(ctx, "ip"); d.Allowed {
		t.Fatal("expected deny when empty")
	}

	time.Sleep(120 * time.Millisecond)
	if d, err := l.Allow(ctx, "ip"); err != nil || !d.Allowed {
		t.Fatalf("expected a token after one interval: %+v, %v", d, err)
	}
}

func TestRedisSharedAcrossInstances(t *testing.T) {
	limiters := newRedisLimiters(t, 3, 50, time.Hour)
	ctx := context.Background()

	var (
		wg      sync.WaitGroup
		allowed atomic.Int64
	)
	for i := range 150 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := limiters[i%len(limiters)].Allow(ctx, "ip")
			if err != nil {
				t.Error(err)
				return
			}
			if d.Allowed {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := allowed.Load(); got != 50 {
		t.Fatalf("allowed = %d across instances, want 50", got)
	}
}

func TestNewRedisValidation(t *testing.T) {
	if _, err := NewRedis(nil, 0, time.Minute, ""); err == nil {
		t.Error("expected error for zero limit")
	}
	if _, err := NewRedis(nil, 10, time.Microsecond, ""); err == nil {
		t.Error("expected error for a window shorter than the limit")
	}
}
