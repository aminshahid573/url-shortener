package httpapi

import (
	"fmt"
	"net/http"
	"testing"
)

func TestListEndpoint(t *testing.T) {
	h := newTestRouter(t)
	for i := range 5 {
		body := fmt.Sprintf(`{"url":"https://example.com/%d","alias":"item-%d"}`, i, i)
		if rec := do(t, h, http.MethodPost, "/api/v1/links", body); rec.Code != http.StatusCreated {
			t.Fatalf("create %d: %d", i, rec.Code)
		}
	}

	seen := map[string]bool{}
	path := "/api/v1/links?limit=2"
	for range 10 {
		rec := do(t, h, http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("list: status %d, body %s", rec.Code, rec.Body)
		}
		page := decode[listLinksResponse](t, rec)
		for _, l := range page.Links {
			if seen[l.Code] {
				t.Fatalf("%s returned twice", l.Code)
			}
			seen[l.Code] = true
		}
		if page.NextCursor == "" {
			break
		}
		path = "/api/v1/links?limit=2&cursor=" + page.NextCursor
	}
	if len(seen) != 5 {
		t.Fatalf("saw %d links, want 5", len(seen))
	}

	for _, q := range []string{"limit=0", "limit=101", "limit=x", "cursor=not*base64"} {
		if rec := do(t, h, http.MethodGet, "/api/v1/links?"+q, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", q, rec.Code)
		}
	}
}

func TestPatchEndpoint(t *testing.T) {
	h := newTestRouter(t)
	do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com","alias":"patchme","expires_at":"2099-01-01T00:00:00Z"}`)

	rec := do(t, h, http.MethodPatch, "/api/v1/links/patchme", `{"url":"https://example.org/new"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch url: %d %s", rec.Code, rec.Body)
	}
	got := decode[linkResponse](t, rec)
	if got.URL != "https://example.org/new" || got.ExpiresAt == nil {
		t.Fatalf("patch url kept expiry? %+v", got)
	}

	rec = do(t, h, http.MethodPatch, "/api/v1/links/patchme", `{"expires_at":null}`)
	if got := decode[linkResponse](t, rec); rec.Code != http.StatusOK || got.ExpiresAt != nil {
		t.Fatalf("clear expiry: %d %+v", rec.Code, got)
	}

	if rec := do(t, h, http.MethodGet, "/patchme", ""); rec.Header().Get("Location") != "https://example.org/new" {
		t.Fatalf("redirect after patch goes to %q", rec.Header().Get("Location"))
	}

	cases := map[string]int{
		`{}`:                                    http.StatusUnprocessableEntity,
		`{"url":"ftp://x"}`:                     http.StatusUnprocessableEntity,
		`{"expires_at":"2000-01-01T00:00:00Z"}`: http.StatusUnprocessableEntity,
		`{"expires_at":"soon"}`:                 http.StatusBadRequest,
		`{"code":"other"}`:                      http.StatusBadRequest,
	}
	for body, want := range cases {
		if rec := do(t, h, http.MethodPatch, "/api/v1/links/patchme", body); rec.Code != want {
			t.Errorf("%s: status %d, want %d", body, rec.Code, want)
		}
	}
	if rec := do(t, h, http.MethodPatch, "/api/v1/links/missing", `{"url":"https://a.com"}`); rec.Code != http.StatusNotFound {
		t.Errorf("missing link: status %d", rec.Code)
	}
}
