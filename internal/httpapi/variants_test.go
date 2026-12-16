package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
)

// hexVisitors returns a fixed visitor ID per user agent, so a test controls
// which variant each visitor gets.
type hexVisitors map[string]string

func (h hexVisitors) ID(_ context.Context, _ string, _ netip.Addr, userAgent string, _ time.Time) (string, error) {
	return h[userAgent], nil
}

func TestSplitLinkAPI(t *testing.T) {
	store := memory.NewClickStore()
	visitors := hexVisitors{
		"zero": "0000000000000000",
		"one":  "0000000000000001",
		"two":  "0000000000000002",
	}
	h := newTestRouter(t, func(o *Options) {
		o.Clicks = syncRecorder{store: store}
		o.Stats = analytics.NewReader(store)
		o.Visitors = visitors
	})

	rec := do(t, h, http.MethodPost, "/api/v1/links", `{"alias":"abtest","variants":[{"url":"https://a.example"},{"name":"blue","url":"https://b.example","weight":2}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	created := decode[linkResponse](t, rec)
	if created.URL != "https://a.example" || len(created.Variants) != 2 ||
		created.Variants[0] != (variant{Name: "a", URL: "https://a.example", Weight: 1}) ||
		created.Variants[1] != (variant{Name: "blue", URL: "https://b.example", Weight: 2}) {
		t.Fatalf("created = %+v", created)
	}

	redirect := func(ua string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/abtest", nil)
		req.Header.Set("User-Agent", ua)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("redirect: %d %v", rec.Code, rec.Header())
		}
		return rec.Header().Get("Location")
	}

	// Weights 1 and 2: roll 0 lands on a, rolls 1 and 2 on blue, every time.
	for range 3 {
		if got := redirect("zero"); got != "https://a.example" {
			t.Fatalf("visitor zero went to %s", got)
		}
		if got := redirect("one"); got != "https://b.example" {
			t.Fatalf("visitor one went to %s", got)
		}
	}
	redirect("two")

	rec = do(t, h, http.MethodGet, "/api/v1/links/abtest/stats", "")
	st := decode[statsResponse](t, rec)
	want := []variantClicks{
		{Name: "a", URL: "https://a.example", Weight: 1, Clicks: 3},
		{Name: "blue", URL: "https://b.example", Weight: 2, Clicks: 4},
	}
	if fmt.Sprint(st.Variants) != fmt.Sprint(want) {
		t.Fatalf("stats variants = %+v, want %+v", st.Variants, want)
	}

	// Reweighting keeps counts, since they are kept by name.
	rec = do(t, h, http.MethodPatch, "/api/v1/links/abtest", `{"variants":[{"url":"https://a2.example","weight":5},{"name":"blue","url":"https://b.example"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body)
	}
	st = decode[statsResponse](t, do(t, h, http.MethodGet, "/api/v1/links/abtest/stats", ""))
	if len(st.Variants) != 2 || st.Variants[0].URL != "https://a2.example" || st.Variants[0].Clicks != 3 || st.Variants[1].Clicks != 4 {
		t.Fatalf("after reweighting: %+v", st.Variants)
	}

	// null turns it back into an ordinary link.
	rec = do(t, h, http.MethodPatch, "/api/v1/links/abtest", `{"variants":null}`)
	if got := decode[linkResponse](t, rec); rec.Code != http.StatusOK || got.Variants != nil || got.URL != "https://a2.example" {
		t.Fatalf("clear: %d %+v", rec.Code, got)
	}
	if strings.Contains(do(t, h, http.MethodGet, "/api/v1/links/abtest", "").Body.String(), "variants") {
		t.Error("ordinary link response mentions variants")
	}
	if got := redirect("one"); got != "https://a2.example" {
		t.Fatalf("after clearing went to %s", got)
	}
}

func TestSplitLinkErrorsAndBatch(t *testing.T) {
	h := newTestRouter(t)

	rec := do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://x.example","variants":[{"url":"https://a.example"},{"url":"https://b.example"}]}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"field":"url"`) {
		t.Errorf("url with variants: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, http.MethodPost, "/api/v1/links", `{"variants":[{"url":"https://a.example"},{"url":"nope"}]}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"field":"variants[1].url"`) {
		t.Errorf("bad variant url: %d %s", rec.Code, rec.Body)
	}

	rec = do(t, h, http.MethodPost, "/api/v1/links/batch", `{"links":[{"variants":[{"url":"https://a.example"},{"url":"https://b.example"}]},{"url":"https://c.example"}]}`)
	if rec.Code != http.StatusMultiStatus && rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"variants":[{"name":"a","url":"https://a.example","weight":1}`) {
		t.Errorf("batch item lost its variants: %s", rec.Body)
	}
}

func TestVariantRoll(t *testing.T) {
	if variantRoll("00000000000000ff") != 255 {
		t.Error("visitor IDs should be used as the roll")
	}
	// Without a usable ID the roll is random; two equal results in a row
	// from 64 random bits would be a bug, not bad luck.
	first, second := variantRoll(""), variantRoll("not hex")
	if first == second {
		t.Error("random rolls repeated")
	}
}
