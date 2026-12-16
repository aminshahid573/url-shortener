package clickstream

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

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
	stream := "test:clicks:" + hex.EncodeToString(b[:])
	t.Cleanup(func() {
		_ = rdb.Del(context.Background(), stream, stream+":dead").Err()
		_ = rdb.Close()
	})
	return rdb, stream
}

// flakyStore wraps a store and fails the first n SaveClicks calls. If
// saveFirst is set, the failing calls still save, which models a crash after
// the write but before the acknowledgement.
type flakyStore struct {
	analytics.Store
	failures  atomic.Int64
	saveFirst bool
}

func (f *flakyStore) SaveClicks(ctx context.Context, clicks []analytics.Click) error {
	if f.failures.Add(-1) >= 0 {
		if f.saveFirst {
			_ = f.Store.SaveClicks(ctx, clicks)
		}
		return errors.New("simulated failure")
	}
	return f.Store.SaveClicks(ctx, clicks)
}

func total(t *testing.T, s analytics.Store, code string) int64 {
	t.Helper()
	st, err := s.Stats(context.Background(), code, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return st.Total
}

func runConsumer(t *testing.T, c *Consumer) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := c.Run(ctx); err != nil {
			t.Error(err)
		}
	}()
	return func() {
		cancel()
		wg.Wait()
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func fastConsumer(t *testing.T, rdb redis.UniversalClient, store analytics.Store, stream, name string) *Consumer {
	t.Helper()
	c, err := NewConsumer(rdb, store, ConsumerConfig{
		Stream:        stream,
		Name:          name,
		Block:         100 * time.Millisecond,
		ClaimIdle:     200 * time.Millisecond,
		ClaimInterval: 100 * time.Millisecond,
	}, discard)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEndToEnd(t *testing.T) {
	rdb, stream := testRedis(t)
	store := memory.NewClickStore()

	stop := runConsumer(t, fastConsumer(t, rdb, store, stream, "c1"))
	defer stop()

	p := NewProducer(rdb, store, ProducerConfig{Stream: stream}, discard)
	for range 1000 {
		p.Record(analytics.Click{Code: "abc", At: time.Now(), Device: analytics.DeviceMobile})
	}
	p.Record(analytics.Click{Code: "abc", Bot: true})
	if err := p.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	waitFor(t, "1000 clicks", func() bool { return total(t, store, "abc") == 1000 })
	if p.Bots() != 1 || p.Dropped() != 0 || p.Fallbacks() != 0 {
		t.Fatalf("bots=%d dropped=%d fallbacks=%d", p.Bots(), p.Dropped(), p.Fallbacks())
	}

	// Acknowledged entries are deleted, so the stream drains.
	waitFor(t, "empty stream", func() bool { return rdb.XLen(context.Background(), stream).Val() == 0 })
}

func TestCrashedConsumerIsTakenOver(t *testing.T) {
	rdb, stream := testRedis(t)
	store := memory.NewClickStore()

	// The first consumer reads the entries and then can never write them.
	broken := &flakyStore{Store: store}
	broken.failures.Store(1 << 30)
	stopBroken := runConsumer(t, fastConsumer(t, rdb, broken, stream, "broken"))

	p := NewProducer(rdb, store, ProducerConfig{Stream: stream}, discard)
	for range 50 {
		p.Record(analytics.Click{Code: "xyz", At: time.Now()})
	}
	if err := p.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "entries pending on the broken consumer", func() bool {
		pend, err := rdb.XPending(context.Background(), stream, DefaultGroup).Result()
		return err == nil && pend.Count == 50
	})
	stopBroken()

	stopHealthy := runConsumer(t, fastConsumer(t, rdb, store, stream, "healthy"))
	defer stopHealthy()

	waitFor(t, "takeover", func() bool { return total(t, store, "xyz") == 50 })
}

func TestRedeliveryIsCountedOnce(t *testing.T) {
	rdb, stream := testRedis(t)
	store := memory.NewClickStore()

	// The first write succeeds but reports failure, so the batch is not
	// acknowledged and gets delivered again.
	lost := &flakyStore{Store: store, saveFirst: true}
	lost.failures.Store(1)

	p := NewProducer(rdb, store, ProducerConfig{Stream: stream}, discard)
	for range 20 {
		p.Record(analytics.Click{Code: "dup", At: time.Now()})
	}
	if err := p.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	stop := runConsumer(t, fastConsumer(t, rdb, lost, stream, "c1"))
	defer stop()

	waitFor(t, "redelivered batch to be acknowledged", func() bool {
		pend, err := rdb.XPending(context.Background(), stream, DefaultGroup).Result()
		return err == nil && pend.Count == 0 && lost.failures.Load() < 0
	})
	if got := total(t, store, "dup"); got != 20 {
		t.Fatalf("total = %d after redelivery, want 20", got)
	}
}

func TestMalformedEntriesAreDeadLettered(t *testing.T) {
	rdb, stream := testRedis(t)
	store := memory.NewClickStore()
	ctx := context.Background()

	if err := rdb.XAdd(ctx, &redis.XAddArgs{Stream: stream, Values: map[string]any{"junk": "1"}}).Err(); err != nil {
		t.Fatal(err)
	}
	good := encode(analytics.Click{ID: "e1", Code: "ok", At: time.Now()})
	if err := rdb.XAdd(ctx, &redis.XAddArgs{Stream: stream, Values: good}).Err(); err != nil {
		t.Fatal(err)
	}

	c := fastConsumer(t, rdb, store, stream, "c1")
	stop := runConsumer(t, c)
	defer stop()

	waitFor(t, "good click stored", func() bool { return total(t, store, "ok") == 1 })
	waitFor(t, "dead letter", func() bool { return rdb.XLen(ctx, c.DeadLetterStream()).Val() == 1 })

	length, pending, err := c.Lag(ctx)
	if err != nil || length != 0 || pending != 0 {
		t.Fatalf("Lag = %d, %d, %v; want empty", length, pending, err)
	}
}

func TestProducerFallsBackWhenRedisIsDown(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", DialTimeout: 50 * time.Millisecond, MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })
	store := memory.NewClickStore()

	p := NewProducer(rdb, store, ProducerConfig{}, discard)
	for range 10 {
		p.Record(analytics.Click{Code: "fb", At: time.Now()})
	}
	if err := p.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := total(t, store, "fb"); got != 10 || p.Fallbacks() != 10 {
		t.Fatalf("stored %d, fallbacks %d; want 10 and 10", got, p.Fallbacks())
	}
}

func TestDecode(t *testing.T) {
	at := time.Date(2026, 5, 6, 7, 8, 9, 123000, time.UTC)
	in := analytics.Click{ID: "evt", Code: "abc", At: at, Referrer: "x.com", Device: "mobile", Visitor: "0123456789abcdef", Variant: "b"}

	values := make(map[string]any)
	for k, v := range encode(in) {
		values[k] = v
	}
	got, err := decode("1-0", values)
	if err != nil || got != in {
		t.Fatalf("round trip = %+v, %v", got, err)
	}

	delete(values, "i")
	if got, _ := decode("1-0", values); got.ID != "1-0" {
		t.Fatalf("missing event ID should fall back to the entry ID, got %q", got.ID)
	}
	if _, err := decode("1-0", map[string]any{"c": "abc", "t": "nope"}); err == nil {
		t.Fatal("expected error for a bad timestamp")
	}
}
