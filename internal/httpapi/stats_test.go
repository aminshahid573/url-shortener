package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
)

// syncRecorder writes clicks straight to the store so tests need no waiting.
type syncRecorder struct {
	store *memory.ClickStore
}

func (s syncRecorder) Record(c analytics.Click) {
	_ = s.store.SaveClicks(context.Background(), []analytics.Click{c})
}

func TestRedirectRecordsClicksAndStats(t *testing.T) {
	store := memory.NewClickStore()
	h := newTestRouter(t, func(o *Options) {
		o.Clicks = syncRecorder{store: store}
		o.Stats = analytics.NewReader(store)
	})

	if rec := do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com","alias":"tracked"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d", rec.Code)
	}

	referrers := []string{"https://News.example.org/post/1", "", "https://news.example.org/other", "javascript:void(0)"}
	for _, ref := range referrers {
		req := httptest.NewRequest(http.MethodGet, "/tracked", nil)
		if ref != "" {
			req.Header.Set("Referer", ref)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound {
			t.Fatalf("redirect status = %d", rec.Code)
		}
	}

	head := httptest.NewRequest(http.MethodHead, "/tracked", nil)
	h.ServeHTTP(httptest.NewRecorder(), head)

	rec := do(t, h, http.MethodGet, "/api/v1/links/tracked/stats?days=7", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("stats status = %d, body %s", rec.Code, rec.Body)
	}
	st := decode[statsResponse](t, rec)

	if st.TotalClicks != 4 {
		t.Errorf("TotalClicks = %d, want 4 (HEAD must not count)", st.TotalClicks)
	}
	if st.LastClickedAt == nil {
		t.Error("LastClickedAt missing")
	}
	if len(st.Daily) != 7 || st.Daily[6].Clicks != 4 {
		t.Errorf("Daily = %+v", st.Daily)
	}
	refs := make(map[string]int64)
	for _, r := range st.TopReferrers {
		refs[r.Referrer] = r.Clicks
	}
	if len(refs) != 2 || refs["news.example.org"] != 2 || refs["(direct)"] != 2 {
		t.Errorf("TopReferrers = %+v", st.TopReferrers)
	}
}

func TestStatsErrors(t *testing.T) {
	store := memory.NewClickStore()
	h := newTestRouter(t, func(o *Options) { o.Stats = analytics.NewReader(store) })

	if rec := do(t, h, http.MethodGet, "/api/v1/links/missing/stats", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown link status = %d, want 404", rec.Code)
	}

	do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com","alias":"exists"}`)
	for _, q := range []string{"days=0", "days=366", "days=abc"} {
		if rec := do(t, h, http.MethodGet, "/api/v1/links/exists/stats?"+q, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400", q, rec.Code)
		}
	}

	rec := do(t, h, http.MethodGet, "/api/v1/links/exists/stats", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	st := decode[statsResponse](t, rec)
	if len(st.Daily) != defaultStatsDays || st.TopReferrers == nil {
		t.Errorf("empty stats should still have %d days and an empty referrer list: %+v", defaultStatsDays, st)
	}
}

func TestStatsRouteDisabledWithoutReader(t *testing.T) {
	h := newTestRouter(t)
	do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com","alias":"plain"}`)

	// Without a stats reader the path falls through to the single-segment routes and 404s.
	if rec := do(t, h, http.MethodGet, "/api/v1/links/plain/stats", ""); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}
