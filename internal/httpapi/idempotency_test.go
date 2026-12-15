package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/aminshahid573/url-shortener/internal/idempotency"
)

func postWithKey(t *testing.T, h http.Handler, path, body, key string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set(idempotencyHeader, key)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestIdempotentCreateReplays(t *testing.T) {
	h := newTestRouter(t, func(o *Options) { o.Idempotency = idempotency.NewMemory() })
	body := `{"url":"https://example.com"}`

	first := postWithKey(t, h, "/api/v1/links", body, "order-123")
	if first.Code != http.StatusCreated {
		t.Fatalf("first: %d %s", first.Code, first.Body)
	}
	second := postWithKey(t, h, "/api/v1/links", body, "order-123")
	if second.Code != http.StatusCreated || second.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("second: %d, replayed=%q", second.Code, second.Header().Get("Idempotent-Replayed"))
	}
	if first.Body.String() != second.Body.String() {
		t.Fatalf("replayed body differs:\n%s\n%s", first.Body, second.Body)
	}
	if second.Header().Get("Location") != first.Header().Get("Location") {
		t.Fatal("Location header not replayed")
	}

	// Without a key every request creates a new link.
	a := decode[linkResponse](t, postWithKey(t, h, "/api/v1/links", body, ""))
	b := decode[linkResponse](t, postWithKey(t, h, "/api/v1/links", body, ""))
	if a.Code == b.Code {
		t.Fatal("requests without a key must not be deduplicated")
	}
}

func TestIdempotencyKeyReuseWithDifferentBody(t *testing.T) {
	h := newTestRouter(t, func(o *Options) { o.Idempotency = idempotency.NewMemory() })

	postWithKey(t, h, "/api/v1/links", `{"url":"https://example.com/a"}`, "k")
	rec := postWithKey(t, h, "/api/v1/links", `{"url":"https://example.com/b"}`, "k")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422", rec.Code)
	}
	if body := decode[errorBody](t, rec); body.Error.Code != "idempotency_key_reused" {
		t.Fatalf("error code %q", body.Error.Code)
	}
}

func TestIdempotencyValidatesKey(t *testing.T) {
	h := newTestRouter(t, func(o *Options) { o.Idempotency = idempotency.NewMemory() })
	for _, key := range []string{strings.Repeat("k", 256), "bad\x01key"} {
		if rec := postWithKey(t, h, "/api/v1/links", `{"url":"https://example.com"}`, key); rec.Code != http.StatusBadRequest {
			t.Errorf("key %q: status %d, want 400", key, rec.Code)
		}
	}
}

func TestIdempotencyInProgressAndServerErrors(t *testing.T) {
	store := idempotency.NewMemory()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	release := make(chan struct{})
	started := make(chan struct{})
	var calls int
	var mu sync.Mutex
	slow := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			close(started)
			<-release
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusCreated)
	})
	h := idempotent(store, logger)(slow)

	done := make(chan *httptest.ResponseRecorder)
	go func() { done <- postWithKey(t, h, "/x", "{}", "k") }()
	<-started

	if rec := postWithKey(t, h, "/x", "{}", "k"); rec.Code != http.StatusConflict {
		t.Fatalf("concurrent retry: status %d, want 409", rec.Code)
	}

	close(release)
	if rec := <-done; rec.Code != http.StatusInternalServerError {
		t.Fatalf("first request: %d", rec.Code)
	}

	// A 5xx is not stored, so the retry runs the handler again.
	if rec := postWithKey(t, h, "/x", "{}", "k"); rec.Code != http.StatusCreated || rec.Header().Get("Idempotent-Replayed") != "" {
		t.Fatalf("retry after 500: status %d, replayed %q", rec.Code, rec.Header().Get("Idempotent-Replayed"))
	}
	if calls != 2 {
		t.Fatalf("handler ran %d times, want 2", calls)
	}
}
