package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aminshahid573/url-shortener/internal/ratelimit"
)

type stubLimiter struct {
	decision ratelimit.Decision
	err      error
	keys     []string
}

func (s *stubLimiter) Allow(_ context.Context, key string, _ int) (ratelimit.Decision, error) {
	s.keys = append(s.keys, key)
	return s.decision, s.err
}

func runRateLimit(t *testing.T, l ratelimit.Limiter) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := (&limitGate{limiter: l, logger: logger}).middleware(next)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/links", nil)
	req.RemoteAddr = "203.0.113.9:1234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, called
}

func TestRateLimitAllowed(t *testing.T) {
	l := &stubLimiter{decision: ratelimit.Decision{Allowed: true, Limit: 10, Remaining: 9, Reset: 6 * time.Second}}
	rec, called := runRateLimit(t, l)

	if !called || rec.Code != http.StatusOK {
		t.Fatalf("called=%v status=%d", called, rec.Code)
	}
	if rec.Header().Get("RateLimit-Remaining") != "9" || rec.Header().Get("RateLimit-Reset") != "6" {
		t.Errorf("headers = %v", rec.Header())
	}
	if len(l.keys) != 1 || l.keys[0] != "ip:203.0.113.9" {
		t.Errorf("keys = %v", l.keys)
	}
}

func TestRateLimitDenied(t *testing.T) {
	l := &stubLimiter{decision: ratelimit.Decision{Limit: 10, RetryAfter: 1500 * time.Millisecond, Reset: time.Minute}}
	rec, called := runRateLimit(t, l)

	if called {
		t.Fatal("next handler should not run")
	}
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "2" {
		t.Errorf("Retry-After = %q, want 2", got)
	}
}

func TestRateLimitFailsOpen(t *testing.T) {
	l := &stubLimiter{err: errors.New("backend down")}
	rec, called := runRateLimit(t, l)
	if !called || rec.Code != http.StatusOK {
		t.Fatalf("called=%v status=%d, want request to pass", called, rec.Code)
	}
}

func TestCreateEndpointIsRateLimited(t *testing.T) {
	limiter, err := ratelimit.NewMemory(2, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(limiter.Close)

	h := newTestRouter(t, func(o *Options) { o.CreateLimiter = limiter })

	for i := range 2 {
		if rec := do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com"}`); rec.Code != http.StatusCreated {
			t.Fatalf("request %d status = %d", i+1, rec.Code)
		}
	}
	if rec := do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com"}`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if rec := do(t, h, http.MethodGet, "/healthz", ""); rec.Code != http.StatusOK {
		t.Fatalf("other routes should not be limited, got %d", rec.Code)
	}
}
