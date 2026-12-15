package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func FuzzClientIP(f *testing.F) {
	f.Add("10.0.0.5:80", "198.51.100.2, 10.1.1.1")
	f.Add("203.0.113.7:5000", "1.1.1.1")
	f.Add("[::ffff:10.0.0.1]:1", "garbage, , 2001:db8::1")
	f.Add("not-an-addr", "")

	resolver := clientIP{trusted: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}

	f.Fuzz(func(t *testing.T, remote, xff string) {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		r.Header.Set("X-Forwarded-For", xff)

		got := resolver.resolve(r)
		if !got.IsValid() {
			return
		}

		peer := parseAddr(remote)
		if !resolver.isTrusted(peer) {
			if got != peer {
				t.Fatalf("untrusted peer %q but resolved %v from header %q", remote, got, xff)
			}
			return
		}
		if got == peer {
			return
		}
		for _, hop := range strings.Split(xff, ",") {
			if parseAddr(strings.TrimSpace(hop)) == got {
				return
			}
		}
		t.Fatalf("resolved %v, which is neither the peer nor in the header %q", got, xff)
	})
}

func FuzzBearerToken(f *testing.F) {
	for _, s := range []string{"Bearer abc", "bearer  x ", "Basic abc", "", "Bearer"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, header string) {
		token, ok := bearerToken(header)
		if ok && (token == "" || token != strings.TrimSpace(token)) {
			t.Fatalf("bearerToken(%q) returned %q", header, token)
		}
	})
}

func FuzzCreateLinkBody(f *testing.F) {
	f.Add(`{"url":"https://example.com"}`)
	f.Add(`{"url":"https://example.com","alias":"abc","expires_at":"2030-01-01T00:00:00Z"}`)
	f.Add(`{"url":`)
	f.Add(`[]`)
	f.Add(`{"url":"https://a.com"}{}`)

	h := newTestRouter(f)

	f.Fuzz(func(t *testing.T, body string) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/links", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code >= 500 {
			t.Fatalf("body %q caused status %d: %s", body, rec.Code, rec.Body)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Fatalf("body %q produced Content-Type %q", body, ct)
		}
	})
}
