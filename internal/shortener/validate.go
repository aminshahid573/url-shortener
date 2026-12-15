package shortener

import (
	"net"
	"net/url"
	"regexp"
	"strings"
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
	if _, blocked := blockedHosts[host]; blocked {
		return "", invalid("url", "cannot point to this service")
	}
	if isLocalHost(host) {
		return "", invalid("url", "must point to a public host")
	}

	u.Host = strings.ToLower(u.Host)
	return u.String(), nil
}

func isLocalHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()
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
