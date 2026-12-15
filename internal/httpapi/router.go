// Package httpapi exposes the service over HTTP.
package httpapi

import (
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/aminshahid573/url-shortener/internal/ratelimit"
)

type Options struct {
	Links LinkService
	// Clicks and Stats are optional. Without them clicks are not tracked
	// and the stats endpoint is not registered.
	Clicks  ClickRecorder
	Stats   StatsReader
	BaseURL string
	Logger  *slog.Logger
	Checks  map[string]Check
	// HSTS enables the Strict-Transport-Security header. Only turn it on behind TLS.
	HSTS bool
	// CreateLimiter limits link creation per client IP. Nil disables limiting.
	CreateLimiter ratelimit.Limiter
	// TrustedProxies are the networks whose X-Forwarded-For header is believed.
	TrustedProxies []netip.Prefix
}

func NewRouter(opts Options) http.Handler {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	links := &linkHandler{
		links:       opts.Links,
		clicks:      opts.Clicks,
		statsReader: opts.Stats,
		baseURL:     opts.BaseURL,
		logger:      logger,
		now:         time.Now,
	}

	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", handleLiveness)
	mux.HandleFunc("GET /readyz", handleReadiness(opts.Checks))

	var create http.Handler = http.HandlerFunc(links.create)
	if opts.CreateLimiter != nil {
		create = rateLimit(opts.CreateLimiter, clientIP{trusted: opts.TrustedProxies}, logger)(create)
	}

	mux.Handle("POST /api/v1/links", create)
	mux.HandleFunc("GET /api/v1/links/{code}", links.get)
	mux.HandleFunc("DELETE /api/v1/links/{code}", links.delete)
	if opts.Stats != nil {
		mux.HandleFunc("GET /api/v1/links/{code}/stats", links.getStats)
	}

	mux.HandleFunc("GET /{code}", links.redirect)

	return chain(mux,
		requestID,
		accessLog(logger),
		recoverer(logger),
		securityHeaders(opts.HSTS),
	)
}
