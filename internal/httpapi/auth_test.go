package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aminshahid573/url-shortener/internal/auth"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
)

func TestBearerToken(t *testing.T) {
	tests := map[string]struct {
		token string
		ok    bool
	}{
		"Bearer abc":   {"abc", true},
		"bearer  abc ": {"abc", true},
		"Basic abc":    {"", false},
		"Bearer":       {"", false},
		"Bearer ":      {"", false},
		"":             {"", false},
	}
	for header, want := range tests {
		got, ok := bearerToken(header)
		if got != want.token || ok != want.ok {
			t.Errorf("bearerToken(%q) = %q, %v; want %q, %v", header, got, ok, want.token, want.ok)
		}
	}
}

func doAuth(t *testing.T, h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAPIKeyAuthAndOwnership(t *testing.T) {
	keys := auth.NewService(memory.NewKeyStore())
	ctx := context.Background()
	alice, _, err := keys.Issue(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, _, err := keys.Issue(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}

	h := newTestRouter(t, func(o *Options) { o.Auth = keys })

	rec := doAuth(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com","alias":"alices"}`, "")
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("no key: status = %d, WWW-Authenticate = %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
	rec = doAuth(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com","alias":"alices"}`, "usk_bogus")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad key: status = %d", rec.Code)
	}

	rec = doAuth(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com","alias":"alices"}`, alice)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: status = %d, body %s", rec.Code, rec.Body)
	}

	if rec := doAuth(t, h, http.MethodGet, "/api/v1/links/alices", "", alice); rec.Code != http.StatusOK {
		t.Errorf("owner get: status = %d", rec.Code)
	}
	if rec := doAuth(t, h, http.MethodGet, "/api/v1/links/alices", "", bob); rec.Code != http.StatusNotFound {
		t.Errorf("other key get: status = %d, want 404", rec.Code)
	}
	if rec := doAuth(t, h, http.MethodDelete, "/api/v1/links/alices", "", bob); rec.Code != http.StatusNotFound {
		t.Errorf("other key delete: status = %d, want 404", rec.Code)
	}

	// Redirects stay public.
	if rec := doAuth(t, h, http.MethodGet, "/alices", "", ""); rec.Code != http.StatusFound {
		t.Errorf("redirect: status = %d", rec.Code)
	}
	if rec := doAuth(t, h, http.MethodGet, "/healthz", "", ""); rec.Code != http.StatusOK {
		t.Errorf("healthz: status = %d", rec.Code)
	}

	if rec := doAuth(t, h, http.MethodDelete, "/api/v1/links/alices", "", alice); rec.Code != http.StatusNoContent {
		t.Errorf("owner delete: status = %d", rec.Code)
	}
}

type failingAuth struct{}

func (failingAuth) Authenticate(context.Context, string) (auth.Key, error) {
	return auth.Key{}, errors.New("database down")
}

func TestAuthBackendError(t *testing.T) {
	h := newTestRouter(t, func(o *Options) { o.Auth = failingAuth{} })
	rec := doAuth(t, h, http.MethodGet, "/api/v1/links/abc", "", "usk_anything")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
}
