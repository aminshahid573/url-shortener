package httpapi

import (
	"log/slog"
	"net/http"
	"net/netip"
)

// ClientIP returns the address of the client that sent r, trusting
// X-Forwarded-For only from the given proxies. See clientIP for the rules.
func ClientIP(r *http.Request, trusted []netip.Prefix) netip.Addr {
	return clientIP{trusted: trusted}.resolve(r)
}

// Instrument adds request IDs, access logs and panic recovery to a handler
// that is served outside the main router, such as the admin panel.
func Instrument(h http.Handler, logger *slog.Logger) http.Handler {
	return chain(h, requestID, accessLog(logger), recoverer(logger))
}
