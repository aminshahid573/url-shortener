package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aminshahid573/url-shortener/internal/shortener"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
)

const testBaseURL = "https://sho.rt"

func newTestRouter(t testing.TB, opts ...func(*Options)) http.Handler {
	t.Helper()
	svc := shortener.NewService(memory.NewLinkStore(), shortener.WithBlockedHosts("sho.rt"))
	o := Options{
		Links:   svc,
		BaseURL: testBaseURL,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	for _, fn := range opts {
		fn(&o)
	}
	return NewRouter(o)
}

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(rec.Body).Decode(&v); err != nil {
		t.Fatalf("decode response: %v (body %q)", err, rec.Body.String())
	}
	return v
}

func TestCreateAndRedirect(t *testing.T) {
	h := newTestRouter(t)

	rec := do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com/page"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", rec.Code, rec.Body)
	}
	link := decode[linkResponse](t, rec)
	if link.ShortURL != testBaseURL+"/"+link.Code {
		t.Errorf("ShortURL = %q", link.ShortURL)
	}
	if loc := rec.Header().Get("Location"); loc != "/api/v1/links/"+link.Code {
		t.Errorf("Location = %q", loc)
	}

	rec = do(t, h, http.MethodGet, "/"+link.Code, "")
	if rec.Code != http.StatusFound {
		t.Fatalf("redirect status = %d", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "https://example.com/page" {
		t.Errorf("Location = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
}

func TestCreateWithAliasAndExpiry(t *testing.T) {
	h := newTestRouter(t)
	exp := time.Now().Add(time.Hour).UTC().Truncate(time.Second)

	body := `{"url":"https://example.com","alias":"launch","expires_at":"` + exp.Format(time.RFC3339) + `"}`
	rec := do(t, h, http.MethodPost, "/api/v1/links", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	link := decode[linkResponse](t, rec)
	if link.Code != "launch" {
		t.Errorf("Code = %q", link.Code)
	}
	if link.ExpiresAt == nil || !link.ExpiresAt.Equal(exp) {
		t.Errorf("ExpiresAt = %v, want %v", link.ExpiresAt, exp)
	}

	rec = do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://other.com","alias":"launch"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate alias status = %d", rec.Code)
	}
}

func TestCreateRejectsBadRequests(t *testing.T) {
	h := newTestRouter(t)

	tests := []struct {
		name   string
		body   string
		ctype  string
		status int
		code   string
	}{
		{"empty body", "", "application/json", http.StatusBadRequest, "bad_request"},
		{"malformed", `{"url":`, "application/json", http.StatusBadRequest, "bad_request"},
		{"unknown field", `{"url":"https://example.com","x":1}`, "application/json", http.StatusBadRequest, "bad_request"},
		{"wrong type", `{"url":42}`, "application/json", http.StatusBadRequest, "bad_request"},
		{"two objects", `{"url":"https://a.com"}{"url":"https://b.com"}`, "application/json", http.StatusBadRequest, "bad_request"},
		{"wrong content type", `{"url":"https://example.com"}`, "text/plain", http.StatusUnsupportedMediaType, "bad_request"},
		{"too large", `{"url":"https://example.com/` + strings.Repeat("a", maxBodyBytes) + `"}`, "application/json", http.StatusRequestEntityTooLarge, "bad_request"},
		{"invalid url", `{"url":"ftp://example.com"}`, "application/json", http.StatusUnprocessableEntity, "validation_failed"},
		{"self link", `{"url":"https://sho.rt/abc"}`, "application/json", http.StatusUnprocessableEntity, "validation_failed"},
		{"past expiry", `{"url":"https://example.com","expires_at":"2000-01-01T00:00:00Z"}`, "application/json", http.StatusUnprocessableEntity, "validation_failed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/links", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", tt.ctype)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tt.status, rec.Body)
			}
			body := decode[errorBody](t, rec)
			if body.Error.Code != tt.code {
				t.Errorf("error code = %q, want %q", body.Error.Code, tt.code)
			}
		})
	}
}

func TestGetAndDelete(t *testing.T) {
	h := newTestRouter(t)

	rec := do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com","alias":"to-delete"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d", rec.Code)
	}

	rec = do(t, h, http.MethodGet, "/api/v1/links/to-delete", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d", rec.Code)
	}
	if got := decode[linkResponse](t, rec); got.URL != "https://example.com" {
		t.Errorf("URL = %q", got.URL)
	}

	rec = do(t, h, http.MethodDelete, "/api/v1/links/to-delete", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d", rec.Code)
	}

	for _, path := range []string{"/api/v1/links/to-delete", "/to-delete"} {
		if rec := do(t, h, http.MethodGet, path, ""); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s after delete status = %d, want 404", path, rec.Code)
		}
	}
}

func TestRedirectUnknownCode(t *testing.T) {
	h := newTestRouter(t)
	rec := do(t, h, http.MethodGet, "/nope123", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	h := newTestRouter(t)
	rec := do(t, h, http.MethodPut, "/api/v1/links", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

type disabler interface {
	Disable(ctx context.Context, code string, disabled bool) (shortener.Link, error)
}

func TestDisabledLinkRedirect(t *testing.T) {
	svc := shortener.NewService(memory.NewLinkStore())
	h := NewRouter(Options{Links: svc, BaseURL: testBaseURL, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com","alias":"spam"}`)

	var d disabler = svc
	if _, err := d.Disable(context.Background(), "spam", true); err != nil {
		t.Fatal(err)
	}

	rec := do(t, h, http.MethodGet, "/spam", "")
	if rec.Code != http.StatusGone || decode[errorBody](t, rec).Error.Code != "link_disabled" {
		t.Fatalf("redirect of disabled link: %d %s", rec.Code, rec.Body)
	}
	got := decode[linkResponse](t, do(t, h, http.MethodGet, "/api/v1/links/spam", ""))
	if got.DisabledAt == nil {
		t.Fatal("API response does not show disabled_at")
	}
}
