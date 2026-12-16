package visitors

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/aminshahid573/url-shortener/internal/analytics"
)

func testRedis(t *testing.T) (redis.UniversalClient, string) {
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
	prefix := "test:" + hex.EncodeToString(b[:]) + ":"
	t.Cleanup(func() {
		ctx := context.Background()
		keys, _ := rdb.Keys(ctx, prefix+"*").Result()
		if len(keys) > 0 {
			rdb.Del(ctx, keys...)
		}
		_ = rdb.Close()
	})
	return rdb, prefix
}

func TestRedisSalts(t *testing.T) {
	rdb, prefix := testRedis(t)
	ctx := context.Background()
	today := time.Now().UTC()

	a := NewRedisSalts(rdb, prefix)
	b := NewRedisSalts(rdb, prefix)
	s1, err := a.Salt(ctx, today)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := b.Salt(ctx, today)
	if err != nil {
		t.Fatal(err)
	}
	if string(s1) != string(s2) || len(s1) != saltSize {
		t.Fatal("replicas got different salts for the same day")
	}

	ttl, err := rdb.TTL(ctx, prefix+startOfDay(today).Format("20060102")).Result()
	if err != nil {
		t.Fatal(err)
	}
	if ttl <= 0 || ttl > saltLifetime {
		t.Errorf("TTL = %v, want within %v", ttl, saltLifetime)
	}

	if _, err := a.Salt(ctx, today.AddDate(0, 0, -3)); err == nil {
		t.Error("expected an error for a day whose salt has been discarded")
	}
}

func TestRedisCounter(t *testing.T) {
	rdb, prefix := testRedis(t)
	ctx := context.Background()
	c := NewRedisCounter(rdb, prefix)

	day1 := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	day2 := day1.AddDate(0, 0, 1)
	clicks := []analytics.Click{
		{Code: "abc", At: day1.Add(time.Hour), Visitor: "a"},
		{Code: "abc", At: day1.Add(2 * time.Hour), Visitor: "a"},
		{Code: "abc", At: day1.Add(3 * time.Hour), Visitor: "b"},
		{Code: "abc", At: day2.Add(time.Hour), Visitor: "a"},
		{Code: "xyz", At: day1.Add(time.Hour), Visitor: "c"},
		{Code: "abc", At: day1.Add(time.Hour)},
		{Code: "abc", At: day1.Add(time.Hour), Visitor: "bot", Bot: true},
	}
	if err := c.AddVisitors(ctx, clicks); err != nil {
		t.Fatal(err)
	}
	// Redelivery of the same batch must not change the counts.
	if err := c.AddVisitors(ctx, clicks); err != nil {
		t.Fatal(err)
	}

	counts, err := c.CountVisitors(ctx, "abc", []time.Time{day1, day2, day2.AddDate(0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	if counts[0] != 2 || counts[1] != 1 || counts[2] != 0 {
		t.Errorf("counts = %v, want [2 1 0]", counts)
	}

	key := c.key("abc", day1)
	ttl, err := rdb.TTL(ctx, key).Result()
	if err != nil {
		t.Fatal(err)
	}
	if ttl <= retention-time.Minute || ttl > retention {
		t.Errorf("TTL = %v, want about %v", ttl, retention)
	}
	rdb.Expire(ctx, key, time.Hour)
	if err := c.AddVisitors(ctx, clicks[:1]); err != nil {
		t.Fatal(err)
	}
	if ttl, _ := rdb.TTL(ctx, key).Result(); ttl > time.Hour {
		t.Errorf("TTL was pushed back to %v by a later visitor", ttl)
	}

	if err := c.AddVisitors(ctx, nil); err != nil {
		t.Errorf("empty batch: %v", err)
	}
	if counts, err := c.CountVisitors(ctx, "abc", nil); err != nil || len(counts) != 0 {
		t.Errorf("no days: %v, %v", counts, err)
	}
}

func TestMemoryCounter(t *testing.T) {
	c := NewMemoryCounter()
	ctx := context.Background()
	day := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return day }

	_ = c.AddVisitors(ctx, []analytics.Click{
		{Code: "abc", At: day.Add(time.Hour), Visitor: "a"},
		{Code: "abc", At: day.Add(2 * time.Hour), Visitor: "a"},
		{Code: "abc", At: day.Add(3 * time.Hour), Visitor: "b"},
		{Code: "abc", At: day.Add(time.Hour)},
		{Code: "abc", At: day.Add(time.Hour), Visitor: "bot", Bot: true},
	})
	counts, _ := c.CountVisitors(ctx, "abc", []time.Time{day, day.AddDate(0, 0, 1)})
	if counts[0] != 2 || counts[1] != 0 {
		t.Errorf("counts = %v, want [2 0]", counts)
	}

	c.now = func() time.Time { return day.Add(retention + 48*time.Hour) }
	_ = c.AddVisitors(ctx, nil)
	if len(c.sets) != 0 {
		t.Error("old days were not dropped")
	}
}
