package cache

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

	"github.com/aminshahid573/url-shortener/internal/shortener"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
)

// countingRepo counts Get calls that reach the underlying store.
type countingRepo struct {
	*memory.LinkStore
	gets  atomic.Int64
	delay time.Duration
}

func (r *countingRepo) Get(ctx context.Context, code string) (shortener.Link, error) {
	r.gets.Add(1)
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	return r.LinkStore.Get(ctx, code)
}

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func testRedis(t *testing.T) redis.UniversalClient {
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
	t.Cleanup(func() { _ = rdb.Close() })
	return rdb
}

func newTestCache(t *testing.T, cfg Config) (*Links, *countingRepo, redis.UniversalClient) {
	t.Helper()
	rdb := testRedis(t)

	var b [6]byte
	_, _ = rand.Read(b[:])
	cfg.KeyPrefix = "test:" + hex.EncodeToString(b[:]) + ":"

	repo := &countingRepo{LinkStore: memory.NewLinkStore()}
	t.Cleanup(func() {
		keys, _ := rdb.Keys(context.Background(), cfg.KeyPrefix+"*").Result()
		if len(keys) > 0 {
			_ = rdb.Del(context.Background(), keys...).Err()
		}
	})
	return NewLinks(repo, rdb, cfg, discard), repo, rdb
}

func TestCacheHitAvoidsRepository(t *testing.T) {
	c, repo, _ := newTestCache(t, Config{})
	ctx := context.Background()

	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := c.Create(ctx, shortener.Link{Code: "abc", URL: "https://example.com", CreatedAt: created}); err != nil {
		t.Fatal(err)
	}

	for range 3 {
		link, err := c.Get(ctx, "abc")
		if err != nil {
			t.Fatal(err)
		}
		if link.URL != "https://example.com" || !link.CreatedAt.Equal(created) {
			t.Fatalf("Get = %+v", link)
		}
	}
	if got := repo.gets.Load(); got != 1 {
		t.Fatalf("repository Gets = %d, want 1", got)
	}
}

func TestNegativeCaching(t *testing.T) {
	c, repo, _ := newTestCache(t, Config{})
	ctx := context.Background()

	for range 3 {
		if _, err := c.Get(ctx, "missing"); !errors.Is(err, shortener.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	}
	if got := repo.gets.Load(); got != 1 {
		t.Fatalf("repository Gets = %d, want 1", got)
	}

	// Creating the code must clear the cached miss.
	if err := c.Create(ctx, shortener.Link{Code: "missing", URL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "missing"); err != nil {
		t.Fatalf("Get after create: %v", err)
	}
}

func TestDeleteInvalidates(t *testing.T) {
	c, _, _ := newTestCache(t, Config{})
	ctx := context.Background()

	if err := c.Create(ctx, shortener.Link{Code: "gone", URL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "gone"); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, "gone", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "gone"); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("Get after delete err = %v, want ErrNotFound", err)
	}
}

func TestTTLCappedAtExpiry(t *testing.T) {
	c, _, rdb := newTestCache(t, Config{TTL: time.Hour})
	ctx := context.Background()

	exp := time.Now().Add(10 * time.Second)
	if err := c.Create(ctx, shortener.Link{Code: "soon", URL: "https://example.com", ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "soon"); err != nil {
		t.Fatal(err)
	}

	ttl, err := rdb.TTL(ctx, c.key("soon")).Result()
	if err != nil {
		t.Fatal(err)
	}
	if ttl <= 0 || ttl > 10*time.Second {
		t.Fatalf("TTL = %v, want at most 10s", ttl)
	}
}

func TestConcurrentMissesCollapse(t *testing.T) {
	c, repo, _ := newTestCache(t, Config{})
	repo.delay = 50 * time.Millisecond
	ctx := context.Background()

	if err := repo.Create(ctx, shortener.Link{Code: "hot", URL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Get(ctx, "hot"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	if got := repo.gets.Load(); got != 1 {
		t.Fatalf("repository Gets = %d, want 1", got)
	}
}

func TestFallsBackWhenRedisIsDown(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{
		Addr:        "127.0.0.1:1",
		DialTimeout: 50 * time.Millisecond,
		MaxRetries:  -1,
	})
	t.Cleanup(func() { _ = rdb.Close() })

	repo := &countingRepo{LinkStore: memory.NewLinkStore()}
	c := NewLinks(repo, rdb, Config{}, discard)
	ctx := context.Background()

	if err := repo.Create(ctx, shortener.Link{Code: "abc", URL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "abc"); err != nil {
		t.Fatalf("Get should fall back to the repository: %v", err)
	}
	if err := c.Delete(ctx, "abc", ""); err == nil {
		t.Fatal("Delete should report that the cache could not be invalidated")
	}
}

func TestUpdateInvalidates(t *testing.T) {
	c, _, _ := newTestCache(t, Config{})
	ctx := context.Background()

	if err := c.Create(ctx, shortener.Link{Code: "moving", URL: "https://old.example"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "moving"); err != nil {
		t.Fatal(err)
	}

	newURL := "https://new.example"
	if _, err := c.Update(ctx, "moving", "", shortener.Update{URL: &newURL}); err != nil {
		t.Fatal(err)
	}
	got, err := c.Get(ctx, "moving")
	if err != nil || got.URL != newURL {
		t.Fatalf("Get after update = %+v, %v", got, err)
	}
}

func TestDisableInvalidates(t *testing.T) {
	c, _, _ := newTestCache(t, Config{})
	ctx := context.Background()

	if err := c.Create(ctx, shortener.Link{Code: "abuse", URL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "abuse"); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	if _, err := c.SetDisabled(ctx, "abuse", at); err != nil {
		t.Fatal(err)
	}
	got, err := c.Get(ctx, "abuse")
	if err != nil || !got.DisabledAt.Equal(at) {
		t.Fatalf("Get after disable = %+v, %v", got, err)
	}
	// The disabled state must survive a round trip through the cache.
	got, err = c.Get(ctx, "abuse")
	if err != nil || !got.Disabled() {
		t.Fatalf("cached copy lost the disabled state: %+v, %v", got, err)
	}
}

func TestCacheKeepsVariants(t *testing.T) {
	c, repo, _ := newTestCache(t, Config{})
	ctx := context.Background()

	variants := []shortener.Variant{
		{Name: "a", URL: "https://a.example", Weight: 2},
		{Name: "b", URL: "https://b.example", Weight: 1},
	}
	if err := c.Create(ctx, shortener.Link{Code: "split", URL: "https://a.example", CreatedAt: time.Now().UTC(), Variants: variants}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		link, err := c.Get(ctx, "split")
		if err != nil {
			t.Fatal(err)
		}
		if len(link.Variants) != 2 || link.Variants[0] != variants[0] || link.Variants[1] != variants[1] {
			t.Fatalf("variants = %+v", link.Variants)
		}
	}
	if repo.gets.Load() != 1 {
		t.Fatalf("second Get missed the cache")
	}
}
