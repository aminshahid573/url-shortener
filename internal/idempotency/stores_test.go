package idempotency

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func stores(t *testing.T) map[string]Store {
	t.Helper()
	out := map[string]Store{"memory": NewMemory()}

	if url := os.Getenv("TEST_REDIS_URL"); url != "" {
		opts, err := redis.ParseURL(url)
		if err != nil {
			t.Fatal(err)
		}
		rdb := redis.NewClient(opts)
		var b [6]byte
		_, _ = rand.Read(b[:])
		prefix := "test:idem:" + hex.EncodeToString(b[:]) + ":"
		t.Cleanup(func() {
			keys, _ := rdb.Keys(context.Background(), prefix+"*").Result()
			if len(keys) > 0 {
				_ = rdb.Del(context.Background(), keys...).Err()
			}
			_ = rdb.Close()
		})
		out["redis"] = NewRedis(rdb, prefix)
	}
	return out
}

func TestStoreLifecycle(t *testing.T) {
	for name, s := range stores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()

			_, claimed, err := s.Begin(ctx, "scope", "fp1", time.Minute)
			if err != nil || !claimed {
				t.Fatalf("first Begin: claimed=%v err=%v", claimed, err)
			}

			rec, claimed, err := s.Begin(ctx, "scope", "fp1", time.Minute)
			if err != nil || claimed || rec.State != StateInProgress || rec.Fingerprint != "fp1" {
				t.Fatalf("second Begin: %+v claimed=%v err=%v", rec, claimed, err)
			}

			done := Record{Fingerprint: "fp1", Status: 201, ContentType: "application/json", Location: "/x", Body: []byte(`{"ok":true}`)}
			if err := s.Complete(ctx, "scope", done, time.Hour); err != nil {
				t.Fatal(err)
			}
			rec, claimed, err = s.Begin(ctx, "scope", "fp1", time.Minute)
			if err != nil || claimed || rec.State != StateDone || rec.Status != 201 || string(rec.Body) != `{"ok":true}` || rec.Location != "/x" {
				t.Fatalf("after Complete: %+v claimed=%v err=%v", rec, claimed, err)
			}

			if err := s.Release(ctx, "scope"); err != nil {
				t.Fatal(err)
			}
			if _, claimed, _ := s.Begin(ctx, "scope", "fp2", time.Minute); !claimed {
				t.Fatal("Begin after Release should claim again")
			}

			if err := s.Complete(ctx, "never-started", done, time.Hour); !errors.Is(err, ErrNotStarted) {
				t.Fatalf("Complete without Begin: err = %v", err)
			}
		})
	}
}

func TestStoreExactlyOneClaim(t *testing.T) {
	for name, s := range stores(t) {
		t.Run(name, func(t *testing.T) {
			var (
				wg      sync.WaitGroup
				claimed atomic.Int64
			)
			for range 50 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, ok, err := s.Begin(context.Background(), "race", "fp", time.Minute)
					if err != nil {
						t.Error(err)
					}
					if ok {
						claimed.Add(1)
					}
				}()
			}
			wg.Wait()
			if got := claimed.Load(); got != 1 {
				t.Fatalf("%d callers claimed the key, want exactly 1", got)
			}
		})
	}
}

func TestMemoryClaimExpires(t *testing.T) {
	m := NewMemory()
	now := time.Unix(1_700_000_000, 0)
	m.now = func() time.Time { return now }

	if _, ok, _ := m.Begin(context.Background(), "s", "fp", time.Minute); !ok {
		t.Fatal("first claim failed")
	}
	now = now.Add(2 * time.Minute)
	if _, ok, _ := m.Begin(context.Background(), "s", "fp", time.Minute); !ok {
		t.Fatal("an expired claim should be taken over")
	}
}

func TestScopeSeparatesCallers(t *testing.T) {
	a := Scope("alice", "POST", "/api/v1/links", "k1")
	b := Scope("bob", "POST", "/api/v1/links", "k1")
	c := Scope("alice", "POST", "/api/v1/links/batch", "k1")
	if a == b || a == c {
		t.Fatal("scopes must differ by owner and path")
	}
	if a != Scope("alice", "POST", "/api/v1/links", "k1") {
		t.Fatal("scope must be deterministic")
	}
}
