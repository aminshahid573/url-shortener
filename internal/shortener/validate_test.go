package shortener

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalizeURL(t *testing.T) {
	blocked := map[string]struct{}{"sho.rt": {}}

	tests := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "plain https", in: "https://example.com/a?b=c", want: "https://example.com/a?b=c"},
		{name: "trims spaces", in: "  https://example.com  ", want: "https://example.com"},
		{name: "lowercases scheme and host", in: "HTTPS://Example.COM/Path", want: "https://example.com/Path"},
		{name: "keeps port", in: "http://example.com:8443/x", want: "http://example.com:8443/x"},
		{name: "empty", in: "", wantErr: true},
		{name: "no scheme", in: "example.com", wantErr: true},
		{name: "ftp", in: "ftp://example.com/file", wantErr: true},
		{name: "javascript", in: "javascript:alert(1)", wantErr: true},
		{name: "credentials", in: "https://user:pass@example.com", wantErr: true},
		{name: "missing host", in: "https:///path", wantErr: true},
		{name: "self link", in: "https://SHO.RT/abc", wantErr: true},
		{name: "localhost", in: "http://localhost:3000", wantErr: true},
		{name: "loopback ip", in: "http://127.0.0.1/", wantErr: true},
		{name: "private ip", in: "http://10.1.2.3/", wantErr: true},
		{name: "ipv6 loopback", in: "http://[::1]/", wantErr: true},
		{name: "too long", in: "https://example.com/" + strings.Repeat("a", MaxURLLength), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeURL(tt.in, blocked)
			if tt.wantErr {
				var ve *ValidationError
				if !errors.As(err, &ve) {
					t.Fatalf("want ValidationError, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestValidateAlias(t *testing.T) {
	valid := []string{"abc", "my-link", "Go_2026", strings.Repeat("a", MaxAliasLength)}
	for _, a := range valid {
		if err := validateAlias(a); err != nil {
			t.Errorf("validateAlias(%q) = %v, want nil", a, err)
		}
	}

	invalidAliases := []string{"ab", strings.Repeat("a", MaxAliasLength+1), "has space", "slash/es", "ünï", "api", "HealthZ"}
	for _, a := range invalidAliases {
		if err := validateAlias(a); err == nil {
			t.Errorf("validateAlias(%q) = nil, want error", a)
		}
	}
}
