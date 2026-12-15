// Package httpapi exposes the service over HTTP.
package httpapi

import (
	"log/slog"
	"net/http"
)

type Options struct {
	Links   LinkService
	BaseURL string
	Logger  *slog.Logger
	Checks  map[string]Check
	// HSTS enables the Strict-Transport-Security header. Only turn it on behind TLS.
	HSTS bool
}

func NewRouter(opts Options) http.Handler {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	links := &linkHandler{links: opts.Links, baseURL: opts.BaseURL, logger: logger}

	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", handleLiveness)
	mux.HandleFunc("GET /readyz", handleReadiness(opts.Checks))

	mux.HandleFunc("POST /api/v1/links", links.create)
	mux.HandleFunc("GET /api/v1/links/{code}", links.get)
	mux.HandleFunc("DELETE /api/v1/links/{code}", links.delete)

	mux.HandleFunc("GET /{code}", links.redirect)

	return chain(mux,
		requestID,
		accessLog(logger),
		recoverer(logger),
		securityHeaders(opts.HSTS),
	)
}
