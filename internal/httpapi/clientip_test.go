package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestClientIP(t *testing.T) {
	resolver := clientIP{trusted: []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("192.168.1.1/32"),
	}}

	tests := []struct {
		name   string
		remote string
		xff    []string
		want   string
	}{
		{"no proxy", "203.0.113.7:5000", nil, "203.0.113.7"},
		{"untrusted peer ignores header", "203.0.113.7:5000", []string{"1.1.1.1"}, "203.0.113.7"},
		{"trusted peer uses header", "10.0.0.5:80", []string{"198.51.100.2"}, "198.51.100.2"},
		{"spoofed left entry ignored", "10.0.0.5:80", []string{"6.6.6.6, 198.51.100.2"}, "198.51.100.2"},
		{"chain of trusted proxies", "10.0.0.5:80", []string{"198.51.100.2, 192.168.1.1, 10.1.1.1"}, "198.51.100.2"},
		{"multiple header lines", "10.0.0.5:80", []string{"198.51.100.2", "10.2.2.2"}, "198.51.100.2"},
		{"garbage stops the walk", "10.0.0.5:80", []string{"198.51.100.2, not-an-ip"}, "10.0.0.5"},
		{"all trusted", "10.0.0.5:80", []string{"10.9.9.9"}, "10.9.9.9"},
		{"ipv4 mapped ipv6", "[::ffff:203.0.113.7]:5000", nil, "203.0.113.7"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tt.remote
			for _, v := range tt.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := resolver.resolve(r).String(); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}
