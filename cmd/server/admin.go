package main

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/aminshahid573/url-shortener/internal/admin"
	"github.com/aminshahid573/url-shortener/internal/adminweb"
	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/auth"
	"github.com/aminshahid573/url-shortener/internal/config"
	"github.com/aminshahid573/url-shortener/internal/ratelimit"
	"github.com/aminshahid573/url-shortener/internal/shortener"
)

// Ten sign-in attempts per IP every 15 minutes is plenty for a person and
// makes guessing passwords impractical.
const (
	loginAttempts = 10
	loginWindow   = 15 * time.Minute
)

// newAdminServer builds the admin panel, or returns nil when it is turned
// off or there is no database to keep accounts in.
func newAdminServer(ctx context.Context, cfg config.Config, store *storage, links *shortener.Service, rdb *redis.Client, logger *slog.Logger) (*http.Server, func(), error) {
	if cfg.Admin.Addr == "" {
		return nil, func() {}, nil
	}
	if store.admin == nil {
		logger.Info("admin panel disabled: it needs DATABASE_URL")
		return nil, func() {}, nil
	}

	svc, err := admin.NewService(store.admin)
	if err != nil {
		return nil, nil, err
	}

	var (
		limiter ratelimit.Limiter
		stop    = func() {}
	)
	if rdb != nil {
		limiter, err = ratelimit.NewRedis(rdb, loginAttempts, loginWindow, "urlshort:rl:")
	} else {
		var mem *ratelimit.Memory
		mem, err = ratelimit.NewMemory(loginAttempts, loginWindow)
		limiter, stop = mem, mem.Close
	}
	if err != nil {
		return nil, nil, err
	}

	checks := make(map[string]adminweb.Check, len(store.checks))
	for name, check := range store.checks {
		checks[name] = adminweb.Check(check)
	}

	handler, err := adminweb.New(adminweb.Options{
		Admin:          svc,
		Links:          links,
		Stats:          analytics.NewReader(store.clicks),
		Keys:           auth.NewService(store.keys),
		Insights:       store.insights,
		Checks:         checks,
		LoginLimiter:   limiter,
		SecureCookie:   cfg.Admin.SecureCookie,
		BaseURL:        cfg.BaseURL,
		TrustedProxies: cfg.RateLimit.TrustedProxies,
		Logger:         logger.With("component", "admin"),
	})
	if err != nil {
		stop()
		return nil, nil, err
	}

	// Expired sessions are rejected on use; this just keeps the table small.
	cleanupCtx, cancel := context.WithCancel(ctx)
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-cleanupCtx.Done():
				return
			case <-t.C:
				if n, err := svc.CleanupSessions(cleanupCtx); err != nil {
					logger.Warn("clean up admin sessions", "err", err)
				} else if n > 0 {
					logger.Debug("removed expired admin sessions", "count", n)
				}
			}
		}
	}()

	srv := &http.Server{
		Addr:              cfg.Admin.Addr,
		Handler:           handler,
		ReadTimeout:       cfg.HTTP.ReadTimeout,
		ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout,
		WriteTimeout:      cfg.HTTP.WriteTimeout,
		IdleTimeout:       cfg.HTTP.IdleTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	return srv, func() { cancel(); stop() }, nil
}
