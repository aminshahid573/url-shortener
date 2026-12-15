package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/metrics"
	"github.com/aminshahid573/url-shortener/internal/shortener"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
)

// benchRouter builds the router with the same middleware stack as production,
// backed by in-memory storage, so the numbers show the cost of the HTTP layer.
func benchRouter(b *testing.B) (http.Handler, *analytics.Recorder) {
	b.Helper()
	clicks := memory.NewClickStore()
	rec := analytics.NewRecorder(clicks, analytics.RecorderConfig{BufferSize: 1 << 20}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	b.Cleanup(func() { _ = rec.Close(b.Context()) })

	h := NewRouter(Options{
		Links:   shortener.NewService(memory.NewLinkStore()),
		Clicks:  rec,
		Stats:   analytics.NewReader(clicks),
		BaseURL: testBaseURL,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Metrics: metrics.NewHTTP(metrics.NewRegistry()),
	})
	return h, rec
}

func BenchmarkRedirect(b *testing.B) {
	h, _ := benchRouter(b)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/links", strings.NewReader(`{"url":"https://example.com/landing","alias":"bench"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		b.Fatalf("setup: status %d", rec.Code)
	}

	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/bench", nil))
			if rec.Code != http.StatusFound {
				b.Errorf("status %d", rec.Code)
				return
			}
		}
	})
}

func BenchmarkCreate(b *testing.B) {
	h, _ := benchRouter(b)
	b.ReportAllocs()

	i := 0
	for b.Loop() {
		i++
		body := `{"url":"https://example.com/` + strconv.Itoa(i) + `"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/links", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			b.Fatalf("status %d", rec.Code)
		}
	}
}

func BenchmarkStats(b *testing.B) {
	clicks := memory.NewClickStore()
	h := NewRouter(Options{
		Links:   shortener.NewService(memory.NewLinkStore()),
		Stats:   analytics.NewReader(clicks),
		BaseURL: testBaseURL,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/links", strings.NewReader(`{"url":"https://example.com","alias":"stats"}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(httptest.NewRecorder(), req)

	batch := make([]analytics.Click, 10_000)
	now := time.Now()
	for i := range batch {
		batch[i] = analytics.Click{Code: "stats", At: now.Add(-time.Duration(i) * time.Minute), Referrer: "r" + strconv.Itoa(i%50) + ".com"}
	}
	if err := clicks.SaveClicks(b.Context(), batch); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	for b.Loop() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/links/stats/stats?days=30", nil))
		if rec.Code != http.StatusOK {
			b.Fatalf("status %d", rec.Code)
		}
	}
}
