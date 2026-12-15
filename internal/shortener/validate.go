package shortener

import (
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxURLLength   = 2048
	MinAliasLength = 3
	MaxAliasLength = 32
)

var aliasPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// reservedAliases collide with routes served by the API itself.
var reservedAliases = map[string]struct{}{
	"api":     {},
	"healthz": {},
	"readyz":  {},
	"metrics": {},
	"static":  {},
	"admin":   {},
}

// normalizeURL validates a destination URL and returns it in canonical form.
// blockedHosts lists hosts that must not be shortened, such as the service's own domain.
func normalizeURL(raw string, blockedHosts map[string]struct{}) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", invalid("url", "is required")
	}
	if len(raw) > MaxURLLength {
		return "", invalid("url", "is too long")
	}
	if !utf8.ValidString(raw) {
		return "", invalid("url", "is not valid UTF-8")
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "", invalid("url", "is not a valid URL")
	}

	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", invalid("url", "must use http or https")
	}
	if u.User != nil {
		return "", invalid("url", "must not contain credentials")
	}

	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", invalid("url", "must include a host")
	}
	if !validHost(host) {
		return "", invalid("url", "has an invalid host")
	}
	if _, err := netip.ParseAddr(host); err != nil && looksNumeric(host) {
		return "", invalid("url", "has an ambiguous numeric host")
	}
	if _, blocked := blockedHosts[host]; blocked {
		return "", invalid("url", "cannot point to this service")
	}
	if isLocalHost(host) {
		return "", invalid("url", "must point to a public host")
	}

	u.Host = strings.ToLower(u.Host)
	out := u.String()
	// Escaping can make the URL longer than the input, so check again.
	if len(out) > MaxURLLength {
		return "", invalid("url", "is too long")
	}
	return out, nil
}

// validHost accepts IP literals and host names made of letters (including
// internationalized ones), digits, '-' and '.'.
func validHost(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	if len(host) > 253 || strings.HasPrefix(host, ".") || strings.Contains(host, "..") {
		return false
	}
	for _, r := range host {
		if r != '-' && r != '.' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func isLocalHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.Zone() != "" || addr.IsLoopback() || addr.IsPrivate() || addr.IsUnspecified() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast()
}

// looksNumeric reports whether browsers would parse host as an IPv4 address,
// which per the WHATWG URL spec is the case when its last label is a decimal
// or 0x-prefixed hex number. Forms like "0x7f.1" or "2130706433" mean
// 127.0.0.1 to a browser but are not recognised by netip.
func looksNumeric(host string) bool {
	host = strings.TrimSuffix(host, ".")
	last := host[strings.LastIndexByte(host, '.')+1:]
	if last == "" {
		return false
	}
	if hex, ok := strings.CutPrefix(last, "0x"); ok {
		return strings.Trim(hex, "0123456789abcdef") == ""
	}
	return strings.Trim(last, "0123456789") == ""
}

func validateAlias(alias string) error {
	if len(alias) < MinAliasLength || len(alias) > MaxAliasLength {
		return invalid("alias", "must be between 3 and 32 characters")
	}
	if !aliasPattern.MatchString(alias) {
		return invalid("alias", "may only contain letters, digits, '-' and '_'")
	}
	if _, reserved := reservedAliases[strings.ToLower(alias)]; reserved {
		return invalid("alias", "is reserved")
	}
	return nil
}

// ValidCode reports whether s could be a short code or alias.
// It is used to reject obviously bad lookups before touching storage.
func ValidCode(s string) bool {
	return len(s) > 0 && len(s) <= MaxAliasLength && aliasPattern.MatchString(s)
}
