package visitors

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/aminshahid573/url-shortener/internal/analytics"
)

// retention is how long daily counts are kept: long enough to answer the
// widest stats window.
const retention = (analytics.MaxDays + 1) * 24 * time.Hour

// RedisCounter keeps one HyperLogLog per link and day. Each uses at most
// 12 KB however many visitors it sees, and far less for small counts, at
// the cost of a standard error of 0.81%. Adding a visitor twice changes
// nothing, so a batch can be retried safely.
type RedisCounter struct {
	rdb    redis.UniversalClient
	prefix string
}

func NewRedisCounter(rdb redis.UniversalClient, prefix string) *RedisCounter {
	if prefix == "" {
		prefix = "urlshort:uv:"
	}
	return &RedisCounter{rdb: rdb, prefix: prefix}
}

func (c *RedisCounter) key(code string, day time.Time) string {
	return c.prefix + code + ":" + startOfDay(day).Format("20060102")
}

func (c *RedisCounter) AddVisitors(ctx context.Context, clicks []analytics.Click) error {
	byKey := make(map[string][]any)
	for _, cl := range clicks {
		if cl.Visitor == "" || cl.Bot {
			continue
		}
		k := c.key(cl.Code, cl.At)
		byKey[k] = append(byKey[k], cl.Visitor)
	}
	if len(byKey) == 0 {
		return nil
	}

	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	_, err := c.rdb.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, k := range keys {
			pipe.PFAdd(ctx, k, byKey[k]...)
			// Set only when the key is new, so the expiry counts from the
			// day's first visitor and is not pushed back by later ones.
			pipe.ExpireNX(ctx, k, retention)
		}
		return nil
	})
	return err
}

func (c *RedisCounter) CountVisitors(ctx context.Context, code string, days []time.Time) ([]int64, error) {
	cmds := make([]*redis.IntCmd, len(days))
	_, err := c.rdb.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for i, d := range days {
			cmds[i] = pipe.PFCount(ctx, c.key(code, d))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	counts := make([]int64, len(days))
	for i, cmd := range cmds {
		counts[i] = cmd.Val()
	}
	return counts, nil
}

// MemoryCounter counts visitors exactly, in process. It is meant for
// development and tests; days older than the stats window are dropped.
type MemoryCounter struct {
	mu   sync.Mutex
	sets map[memoryKey]map[string]struct{}
	now  func() time.Time
}

type memoryKey struct {
	code string
	day  time.Time
}

func NewMemoryCounter() *MemoryCounter {
	return &MemoryCounter{sets: make(map[memoryKey]map[string]struct{}), now: time.Now}
}

func (c *MemoryCounter) AddVisitors(_ context.Context, clicks []analytics.Click) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	cutoff := startOfDay(c.now()).Add(-retention)
	for k := range c.sets {
		if k.day.Before(cutoff) {
			delete(c.sets, k)
		}
	}

	for _, cl := range clicks {
		if cl.Visitor == "" || cl.Bot {
			continue
		}
		k := memoryKey{code: cl.Code, day: startOfDay(cl.At)}
		set := c.sets[k]
		if set == nil {
			set = make(map[string]struct{})
			c.sets[k] = set
		}
		set[cl.Visitor] = struct{}{}
	}
	return nil
}

func (c *MemoryCounter) CountVisitors(_ context.Context, code string, days []time.Time) ([]int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	counts := make([]int64, len(days))
	for i, d := range days {
		counts[i] = int64(len(c.sets[memoryKey{code: code, day: startOfDay(d)}]))
	}
	return counts, nil
}
