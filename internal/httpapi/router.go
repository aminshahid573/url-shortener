// Package httpapi exposes the service over HTTP.
package httpapi

import (
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/aminshahid573/url-shortener/internal/idempotency"
	"github.com/aminshahid573/url-shortener/internal/metrics"
	"github.com/aminshahid573/url-shortener/internal/ratelimit"
)

type Options struct {
	Links LinkService
	// Clicks and Stats are optional. Without them clicks are not tracked
	// and the stats endpoint is not registered.
	Clicks ClickRecorder
	Stats  StatsReader
	// Visitors, if set, gives each click an anonymous visitor ID so that
	// unique visitors can be counted.
	Visitors VisitorHasher
	BaseURL  string
	Logger   *slog.Logger
	Checks   map[string]Check
	// HSTS enables the Strict-Transport-Security header. Only turn it on behind TLS.
	HSTS bool
	// Auth protects the /api/v1 routes with API keys. Nil leaves them open.
	Auth Authenticator
	// CreateLimiter limits link creation per API key or client IP. Nil disables limiting.
	CreateLimiter ratelimit.Limiter
	// TrustedProxies are the networks whose X-Forwarded-For header is believed.
	TrustedProxies []netip.Prefix
	// Metrics records request metrics. Nil disables them.
	Metrics *metrics.HTTP
	// Idempotency stores responses for requests sent with an Idempotency-Key
	// header. Nil disables idempotency support.
	Idempotency idempotency.Store
	// Tracing creates a server span for every request except health checks,
	// continuing traces started by the caller.
	Tracing bool
}

func NewRouter(opts Options) http.Handler {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	links := &linkHandler{
		links:       opts.Links,
		clicks:      opts.Clicks,
		visitors:    opts.Visitors,
		ips:         clientIP{trusted: opts.TrustedProxies},
		statsReader: opts.Stats,
		baseURL:     opts.BaseURL,
		logger:      logger,
		now:         time.Now,
	}

	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", handleLiveness)
	mux.HandleFunc("GET /readyz", handleReadiness(opts.Checks))

	api := func(h http.HandlerFunc, extra ...middleware) http.Handler {
		var mws []middleware
		if opts.Auth != nil {
			mws = append(mws, requireAPIKey(opts.Auth, logger))
		}
		return chain(h, append(mws, extra...)...)
	}

	// Replayed responses skip the rate limit, so idempotency runs first.
	var createMW, batchMW []middleware
	if opts.Idempotency != nil {
		createMW = append(createMW, idempotent(opts.Idempotency, logger))
		batchMW = append(batchMW, idempotent(opts.Idempotency, logger))
	}
	if opts.CreateLimiter != nil {
		links.limits = &limitGate{limiter: opts.CreateLimiter, ips: clientIP{trusted: opts.TrustedProxies}, logger: logger}
		createMW = append(createMW, links.limits.middleware)
	}

	mux.Handle("POST /api/v1/links", api(links.create, createMW...))
	mux.Handle("POST /api/v1/links/batch", api(links.createBatch, batchMW...))
	mux.Handle("GET /api/v1/links", api(links.list))
	mux.Handle("GET /api/v1/links/{code}", api(links.get))
	mux.Handle("GET /api/v1/links/{code}/qr", api(links.qr))
	mux.Handle("PATCH /api/v1/links/{code}", api(links.update))
	mux.Handle("DELETE /api/v1/links/{code}", api(links.delete))
	if opts.Stats != nil {
		mux.Handle("GET /api/v1/links/{code}/stats", api(links.getStats))
	}

	mux.HandleFunc("GET /api/v1/openapi.yaml", serveOpenAPI)

	mux.HandleFunc("GET /{code}", links.redirect)

	mws := []middleware{requestID}
	if opts.Tracing {
		mws = append(mws, otelhttp.NewMiddleware("http.server",
			otelhttp.WithFilter(func(r *http.Request) bool {
				return r.URL.Path != "/healthz" && r.URL.Path != "/readyz"
			}),
			otelhttp.WithSpanNameFormatter(spanName),
		))
	}
	mws = append(mws, accessLog(logger))
	if opts.Metrics != nil {
		mws = append(mws, opts.Metrics.Middleware)
	}
	mws = append(mws, recoverer(logger), securityHeaders(opts.HSTS))
	if opts.Tracing {
		mws = append(mws, routeAttribute)
	}

	return chain(mux, mws...)
}
