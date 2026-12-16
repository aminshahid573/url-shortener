package visitors

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var noon = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func TestHasherIDs(t *testing.T) {
	h := NewHasher(NewMemorySalts())
	ctx := context.Background()
	id := func(code, addr, ua string, at time.Time) string {
		t.Helper()
		v, err := h.ID(ctx, code, netip.MustParseAddr(addr), ua, at)
		if err != nil {
			t.Fatal(err)
		}
		if len(v) != 16 {
			t.Fatalf("id %q is not 16 hex characters", v)
		}
		return v
	}

	base := id("abc", "203.0.113.7", "Firefox", noon)
	same := map[string]string{
		"later the same day": id("abc", "203.0.113.7", "Firefox", noon.Add(11*time.Hour)),
		"IPv4-mapped IPv6":   id("abc", "::ffff:203.0.113.7", "Firefox", noon),
	}
	for name, v := range same {
		if v != base {
			t.Errorf("%s: got a different ID", name)
		}
	}

	differs := map[string]string{
		"other link":       id("abd", "203.0.113.7", "Firefox", noon),
		"other address":    id("abc", "203.0.113.8", "Firefox", noon),
		"other user agent": id("abc", "203.0.113.7", "Chrome", noon),
		"next day":         id("abc", "203.0.113.7", "Firefox", noon.Add(12*time.Hour)),
	}
	for name, v := range differs {
		if v == base {
			t.Errorf("%s: got the same ID", name)
		}
	}

	// Separator bytes keep fields from running into each other.
	if id("ab", "203.0.113.7", "cFirefox", noon) == id("abc", "203.0.113.7", "Firefox", noon) {
		t.Error("fields are ambiguous")
	}

	if id("abc", "2001:db8:1:2::1", "Firefox", noon) != id("abc", "2001:db8:1:2:aaaa:bbbb:cccc:dddd", "Firefox", noon) {
		t.Error("addresses in the same IPv6 /64 should be one visitor")
	}
	if id("abc", "2001:db8:1:2::1", "Firefox", noon) == id("abc", "2001:db8:1:3::1", "Firefox", noon) {
		t.Error("different IPv6 /64 networks should be different visitors")
	}

	if _, err := h.ID(ctx, "abc", netip.Addr{}, "Firefox", noon); err != nil {
		t.Errorf("unknown address: %v", err)
	}
}

type funcSalts func(ctx context.Context, day time.Time) ([]byte, error)

func (f funcSalts) Salt(ctx context.Context, day time.Time) ([]byte, error) { return f(ctx, day) }

func TestHasherSaltErrors(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	h := NewHasher(funcSalts(func(context.Context, time.Time) ([]byte, error) {
		if fail.Load() {
			return nil, errors.New("redis down")
		}
		return make([]byte, saltSize), nil
	}))

	addr := netip.MustParseAddr("203.0.113.7")
	if _, err := h.ID(context.Background(), "abc", addr, "", noon); err == nil {
		t.Fatal("expected an error while the salt is unavailable")
	}
	fail.Store(false)
	if _, err := h.ID(context.Background(), "abc", addr, "", noon); err != nil {
		t.Fatalf("failure was cached: %v", err)
	}

	short := NewHasher(funcSalts(func(context.Context, time.Time) ([]byte, error) { return []byte("tiny"), nil }))
	if _, err := short.ID(context.Background(), "abc", addr, "", noon); err == nil {
		t.Error("a short salt was accepted")
	}
}

func TestHasherFetchesEachSaltOnce(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	h := NewHasher(funcSalts(func(context.Context, time.Time) ([]byte, error) {
		calls.Add(1)
		<-release
		return make([]byte, saltSize), nil
	}))

	var wg sync.WaitGroup
	errs := make(chan error, 50)
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := h.ID(context.Background(), "abc", netip.MustParseAddr("203.0.113.7"), "", noon)
			errs <- err
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("salt fetched %d times, want 1", n)
	}

	// Cached now.
	if _, err := h.ID(context.Background(), "abc", netip.MustParseAddr("203.0.113.7"), "", noon); err != nil || calls.Load() != 1 {
		t.Errorf("err = %v, calls = %d", err, calls.Load())
	}
}

func TestHasherCallerGivesUp(t *testing.T) {
	release := make(chan struct{})
	var sawCancel atomic.Bool
	h := NewHasher(funcSalts(func(ctx context.Context, _ time.Time) ([]byte, error) {
		<-release
		sawCancel.Store(ctx.Err() != nil)
		return make([]byte, saltSize), nil
	}))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.ID(ctx, "abc", netip.MustParseAddr("203.0.113.7"), "", noon); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	close(release)

	// The fetch carried on for everyone else and was not cancelled with
	// the first caller.
	if _, err := h.ID(context.Background(), "abc", netip.MustParseAddr("203.0.113.7"), "", noon); err != nil {
		t.Fatal(err)
	}
	if sawCancel.Load() {
		t.Error("salt fetch was cancelled by the caller that gave up")
	}
}

func TestHasherKeepsNewestDay(t *testing.T) {
	h := NewHasher(NewMemorySalts())
	addr := netip.MustParseAddr("203.0.113.7")
	before := noon.Add(11*time.Hour + 59*time.Minute)
	after := before.Add(2 * time.Minute)

	a1, _ := h.ID(context.Background(), "abc", addr, "", after)
	if _, err := h.ID(context.Background(), "abc", addr, "", before); err != nil {
		t.Fatal(err)
	}
	a2, _ := h.ID(context.Background(), "abc", addr, "", after)
	if a1 != a2 {
		t.Error("a late click from yesterday replaced today's salt")
	}
	if !h.day.Equal(startOfDay(after)) {
		t.Errorf("cached day = %v", h.day)
	}
}

func TestMemorySalts(t *testing.T) {
	m := NewMemorySalts()
	now := noon
	m.now = func() time.Time { return now }
	ctx := context.Background()

	s1, err := m.Salt(ctx, noon)
	if err != nil {
		t.Fatal(err)
	}
	s2, _ := m.Salt(ctx, noon.Add(-11*time.Hour))
	if string(s1) != string(s2) || len(s1) != saltSize {
		t.Error("salt changed within a day")
	}
	next, _ := m.Salt(ctx, noon.Add(24*time.Hour))
	if string(next) == string(s1) {
		t.Error("two days share a salt")
	}

	// Two days after midnight the salt is gone for good.
	now = startOfDay(noon).Add(saltLifetime)
	if _, err := m.Salt(ctx, noon); err == nil {
		t.Error("expected an error for a discarded day")
	}
	if _, ok := m.salts[startOfDay(noon)]; ok {
		t.Error("expired salt still held")
	}
}
