package shortener

import (
	"net/url"
	"strings"
	"testing"
)

func FuzzNormalizeURL(f *testing.F) {
	seeds := []string{
		"https://example.com",
		"HTTP://Example.COM:8080/Path?q=1#frag",
		"https://user:pass@example.com",
		"javascript:alert(1)",
		"http://127.0.0.1/",
		"http://[::1]:80/",
		"https://sho.rt/abc",
		"https://example.com/%zz",
		"  https://example.com/a b  ",
		"https:///path",
		"http://localhost.",
		"http://0x7f.1/",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	blocked := map[string]struct{}{"sho.rt": {}}

	f.Fuzz(func(t *testing.T, raw string) {
		got, err := normalizeURL(raw, blocked)
		if err != nil {
			return
		}

		u, err := url.Parse(got)
		if err != nil {
			t.Fatalf("normalized %q to unparseable %q: %v", raw, got, err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			t.Fatalf("normalized %q to scheme %q", raw, u.Scheme)
		}
		if u.User != nil {
			t.Fatalf("normalized %q kept credentials: %q", raw, got)
		}
		host := u.Hostname()
		if host == "" || host != strings.ToLower(host) {
			t.Fatalf("normalized %q has bad host %q", raw, host)
		}
		if _, isBlocked := blocked[host]; isBlocked {
			t.Fatalf("normalized %q points at a blocked host", raw)
		}
		if len(got) > MaxURLLength*3 {
			t.Fatalf("normalized URL grew unreasonably: %d bytes", len(got))
		}

		// Normalizing twice must give the same result, otherwise stored URLs
		// would change every time they are re-validated.
		again, err := normalizeURL(got, blocked)
		if err != nil {
			t.Fatalf("normalized %q to %q, which is then rejected: %v", raw, got, err)
		}
		if again != got {
			t.Fatalf("not idempotent: %q -> %q -> %q", raw, got, again)
		}
	})
}

func FuzzValidateAlias(f *testing.F) {
	for _, s := range []string{"abc", "my-link", "api", "a b", "ünï", "x/y", strings.Repeat("a", 40)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, alias string) {
		if validateAlias(alias) == nil && !ValidCode(alias) {
			t.Fatalf("alias %q accepted for creation but rejected for lookup", alias)
		}
	})
}
