// Package httpapi exposes the service over HTTP.
package httpapi

import (
	"log/slog"
	"net/http"
)

type Options struct {
	Logger *slog.Logger
	Checks map[string]Check
}

func NewRouter(opts Options) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", handleLiveness)
	mux.HandleFunc("GET /readyz", handleReadiness(opts.Checks))

	return mux
}
