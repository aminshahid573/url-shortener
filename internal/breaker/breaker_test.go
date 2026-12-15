package breaker

import (
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func call(t *testing.T, b *Breaker, success bool) error {
	t.Helper()
	done, err := b.Allow()
	if err != nil {
		return err
	}
	done(success)
	return nil
}

func TestBreakerLifecycle(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	var transitions []string
	b := New(Config{Threshold: 3, Cooldown: 10 * time.Second, OnStateChange: func(from, to State) {
		transitions = append(transitions, from.String()+">"+to.String())
	}})
	b.now = func() time.Time { return now }

	// Failures below the threshold, interrupted by a success, do not trip it.
	for _, ok := range []bool{false, false, true, false, false} {
		if err := call(t, b, ok); err != nil {
			t.Fatal(err)
		}
	}
	if b.State() != Closed {
		t.Fatalf("state = %v, want closed", b.State())
	}

	if err := call(t, b, false); err != nil {
		t.Fatal(err)
	}
	if b.State() != Open {
		t.Fatalf("state = %v after 3 consecutive failures, want open", b.State())
	}
	if err := call(t, b, true); !errors.Is(err, ErrOpen) {
		t.Fatalf("call while open: err = %v", err)
	}

	// After the cooldown exactly one trial is let through.
	now = now.Add(10 * time.Second)
	done, err := b.Allow()
	if err != nil {
		t.Fatalf("trial call: %v", err)
	}
	if _, err := b.Allow(); !errors.Is(err, ErrOpen) {
		t.Fatal("a second concurrent trial must be rejected")
	}
	done(false)
	if b.State() != Open {
		t.Fatalf("failed trial: state = %v, want open", b.State())
	}

	now = now.Add(10 * time.Second)
	if err := call(t, b, true); err != nil {
		t.Fatal(err)
	}
	if b.State() != Closed {
		t.Fatalf("successful trial: state = %v, want closed", b.State())
	}

	want := "[closed>open open>half-open half-open>open open>half-open half-open>closed]"
	if got := fmtSlice(transitions); got != want {
		t.Fatalf("transitions = %s\nwant %s", got, want)
	}
}

func fmtSlice(s []string) string {
	out := "["
	for i, v := range s {
		if i > 0 {
			out += " "
		}
		out += v
	}
	return out + "]"
}

func TestDoneIsIdempotent(t *testing.T) {
	b := New(Config{Threshold: 2})
	done, _ := b.Allow()
	done(false)
	done(false)
	if b.State() != Closed {
		t.Fatal("reporting the same call twice must count once")
	}
}

func TestBreakerConcurrentUse(t *testing.T) {
	b := New(Config{Threshold: 1000})
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				if done, err := b.Allow(); err == nil {
					done(i%2 == 0)
				}
			}
		}()
	}
	wg.Wait()
}

func TestRedisHookShortCircuits(t *testing.T) {
	var dials atomic.Int64
	rdb := redis.NewClient(&redis.Options{
		Addr:        "127.0.0.1:1",
		DialTimeout: 100 * time.Millisecond,
		MaxRetries:  -1,
		Dialer: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dials.Add(1)
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	})
	t.Cleanup(func() { _ = rdb.Close() })

	b := New(Config{Threshold: 3, Cooldown: time.Hour})
	rdb.AddHook(NewRedisHook(b))
	ctx := context.Background()

	for range 3 {
		if err := rdb.Get(ctx, "k").Err(); err == nil || errors.Is(err, ErrOpen) {
			t.Fatalf("expected a connection error, got %v", err)
		}
	}

	dialsBefore := dials.Load()
	start := time.Now()
	for range 100 {
		if err := rdb.Get(ctx, "k").Err(); !errors.Is(err, ErrOpen) {
			t.Fatalf("err = %v, want ErrOpen", err)
		}
	}
	if _, err := rdb.Pipelined(ctx, func(p redis.Pipeliner) error {
		p.Get(ctx, "a")
		return nil
	}); !errors.Is(err, ErrOpen) {
		t.Fatalf("pipeline err = %v, want ErrOpen", err)
	}
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("open breaker took %v for 100 calls, should not touch the network", elapsed)
	}
	if got := dials.Load() - dialsBefore; got != 0 {
		t.Fatalf("dialed %d times while open, want 0", got)
	}
}

func TestRedisHookIgnoresReplyErrors(t *testing.T) {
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

	b := New(Config{Threshold: 2})
	rdb.AddHook(NewRedisHook(b))
	ctx := context.Background()

	for range 5 {
		_ = rdb.Get(ctx, "breaker-test-missing-key").Err()
		_ = rdb.XPending(ctx, "breaker-test-missing-stream", "g").Err()
	}
	if b.State() != Closed {
		t.Fatalf("missing keys and NOGROUP replies opened the breaker")
	}
}

func TestRedisHookRecoversAfterRestart(t *testing.T) {
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("TEST_REDIS_URL not set")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}

	// A dialer that can be switched off stands in for a Redis restart.
	var down atomic.Bool
	opts.MaxRetries = -1
	opts.Dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if down.Load() {
			return nil, errors.New("connection refused")
		}
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
	down.Store(true)
	rdb := redis.NewClient(opts)
	t.Cleanup(func() { _ = rdb.Close() })

	b := New(Config{Threshold: 2, Cooldown: 1500 * time.Millisecond})
	rdb.AddHook(NewRedisHook(b))
	ctx := context.Background()

	for range 2 {
		_ = rdb.Ping(ctx).Err()
	}
	if b.State() != Open {
		t.Fatalf("state = %v, want open", b.State())
	}

	down.Store(false)
	time.Sleep(1600 * time.Millisecond)

	// The trial needs a new connection, whose handshake must not be blocked
	// by the half-open breaker.
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("trial after recovery failed: %v", err)
	}
	if b.State() != Closed {
		t.Fatalf("state = %v after a successful trial, want closed", b.State())
	}
}
