package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"

	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/auth"
	"github.com/aminshahid573/url-shortener/internal/cache"
	"github.com/aminshahid573/url-shortener/internal/config"
	"github.com/aminshahid573/url-shortener/internal/httpapi"
	"github.com/aminshahid573/url-shortener/internal/idempotency"
	"github.com/aminshahid573/url-shortener/internal/logx"
	"github.com/aminshahid573/url-shortener/internal/metrics"
	"github.com/aminshahid573/url-shortener/internal/ratelimit"
	"github.com/aminshahid573/url-shortener/internal/shortener"
)

// version is set at build time with -ldflags.
var version = "dev"

func main() {
	if err := run(); err != nil {
		slog.Error("server exited", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger := newLogger(cfg.Log)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := openStorage(ctx, cfg.Database, logger)
	if err != nil {
		return err
	}
	defer store.close()

	reg := metrics.NewRegistry()
	if store.poolStats != nil {
		registerPoolMetrics(reg, store.poolStats)
	}

	var rdb *redis.Client
	if cfg.Redis.URL != "" {
		rdb, err = openRedis(ctx, cfg.Redis.URL)
		if err != nil {
			return err
		}
		defer func() {
			if err := rdb.Close(); err != nil {
				logger.Warn("close redis client", "err", err)
			}
		}()
		store.checks["redis"] = func(ctx context.Context) error { return rdb.Ping(ctx).Err() }
	}

	linkRepo := store.links
	if rdb != nil {
		linkRepo = cache.NewLinks(store.links, rdb, cache.Config{
			TTL:         cfg.Redis.CacheTTL,
			NegativeTTL: cfg.Redis.NegativeTTL,
			Registerer:  reg,
		}, logger)
	}

	links := shortener.NewService(
		linkRepo,
		shortener.WithBlockedHosts(cfg.BaseHost()),
	)

	recorder := analytics.NewRecorder(store.clicks, analytics.RecorderConfig{
		BufferSize:    cfg.Analytics.BufferSize,
		BatchSize:     cfg.Analytics.BatchSize,
		FlushInterval: cfg.Analytics.FlushInterval,
	}, logger)
	reg.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{
		Namespace: "urlshort",
		Name:      "clicks_dropped_total",
		Help:      "Clicks discarded because the analytics buffer was full.",
	}, func() float64 { return float64(recorder.Dropped()) }))
	reg.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{
		Namespace: "urlshort",
		Name:      "bot_clicks_total",
		Help:      "Redirects served to crawlers and link preview fetchers, which are not counted as clicks.",
	}, func() float64 { return float64(recorder.Bots()) }))

	// Deferred before the server starts, so it runs after the server has
	// stopped and no more clicks can arrive.
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
		defer cancel()
		if err := recorder.Close(ctx); err != nil {
			logger.Error("flush pending clicks", "err", err, "dropped", recorder.Dropped())
		}
	}()

	routerOpts := httpapi.Options{
		Links:          links,
		Clicks:         recorder,
		Stats:          analytics.NewReader(store.clicks),
		Checks:         store.checks,
		BaseURL:        cfg.BaseURL,
		Logger:         logger,
		HSTS:           cfg.IsProduction() && strings.HasPrefix(cfg.BaseURL, "https://"),
		TrustedProxies: cfg.RateLimit.TrustedProxies,
		Metrics:        metrics.NewHTTP(reg),
		Idempotency:    idempotency.NewMemory(),
	}
	if rdb != nil {
		routerOpts.Idempotency = idempotency.NewRedis(rdb, "")
	}

	if cfg.AuthEnabled {
		routerOpts.Auth = auth.NewService(store.keys)
	} else {
		logger.Warn("API authentication is disabled")
	}

	if cfg.RateLimit.Enabled {
		limiter, closeLimiter, err := newLimiter(cfg.RateLimit, rdb)
		if err != nil {
			return fmt.Errorf("rate limiter: %w", err)
		}
		defer closeLimiter()
		routerOpts.CreateLimiter = limiter
	}

	handler := httpapi.NewRouter(routerOpts)

	srv := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           handler,
		ReadTimeout:       cfg.HTTP.ReadTimeout,
		ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout,
		WriteTimeout:      cfg.HTTP.WriteTimeout,
		IdleTimeout:       cfg.HTTP.IdleTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	servers := []namedServer{{name: "api", srv: srv}}
	if cfg.MetricsAddr != "" {
		servers = append(servers, namedServer{name: "metrics", srv: &http.Server{
			Addr:              cfg.MetricsAddr,
			Handler:           metrics.Handler(reg),
			ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout,
			ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
		}})
	}

	logger.Info("starting", "env", cfg.Env, "version", version)
	if err := serve(ctx, logger, cfg.HTTP.ShutdownTimeout, servers...); err != nil {
		return err
	}
	logger.Info("server stopped")
	return nil
}

// newLimiter shares limits through Redis when it is available, so that every
// replica enforces the same quota. Otherwise each process limits on its own.
func newLimiter(cfg config.RateLimit, rdb *redis.Client) (ratelimit.Limiter, func(), error) {
	if rdb != nil {
		l, err := ratelimit.NewRedis(rdb, cfg.Requests, cfg.Window, "")
		return l, func() {}, err
	}
	l, err := ratelimit.NewMemory(cfg.Requests, cfg.Window)
	if err != nil {
		return nil, nil, err
	}
	return l, l.Close, nil
}

func newLogger(cfg config.Log) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.Level}
	if cfg.Format == "text" {
		return slog.New(logx.NewContextHandler(slog.NewTextHandler(os.Stdout, opts)))
	}
	return slog.New(logx.NewContextHandler(slog.NewJSONHandler(os.Stdout, opts)))
}
