package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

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
	"github.com/aminshahid573/url-shortener/internal/storage/postgres"
	"github.com/aminshahid573/url-shortener/internal/tracing"
)

// version is set at build time with -ldflags.
var version = "dev"

// Usage:
//
//	server           run the HTTP server
//	server migrate   apply database migrations and exit
//	server version   print the version and exit
func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}

	var err error
	switch cmd {
	case "serve":
		err = run()
	case "migrate":
		err = migrate()
	case "version":
		fmt.Println(version)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q, expected serve, migrate or version\n", cmd)
		os.Exit(2)
	}
	if err != nil {
		slog.Error("exited with error", "command", cmd, "err", err)
		os.Exit(1)
	}
}

// migrate applies pending migrations. It is meant to run as an init container
// or job before new code starts; the advisory lock in postgres.Migrate makes
// it safe for several pods to run it at once.
func migrate() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.Database.URL == "" {
		return errors.New("DATABASE_URL is not set")
	}
	logger := newLogger(cfg.Log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := postgres.Connect(ctx, postgres.PoolConfig{URL: cfg.Database.URL, MaxConns: 2})
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := postgres.Migrate(ctx, pool, logger); err != nil {
		return err
	}
	logger.Info("migrations up to date")

	// Splitting existing clicks into monthly partitions can take a while on
	// a large table, so it is done here rather than by the first server.
	if err := postgres.NewPartitions(pool, cfg.Database.ClickRetentionMonths, logger).Maintain(ctx); err != nil {
		return fmt.Errorf("maintain click partitions: %w", err)
	}
	return nil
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

	shutdownTracing, err := tracing.Setup(ctx, tracing.Config{
		Enabled:     cfg.Tracing.Enabled,
		SampleRatio: cfg.Tracing.SampleRatio,
		Version:     version,
		Environment: cfg.Env,
	})
	if err != nil {
		return err
	}
	// Registered first so it runs last, after everything that creates spans.
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdownTracing(ctx); err != nil {
			logger.Warn("flush traces", "err", err)
		}
	}()

	store, err := openStorage(ctx, cfg.Database, cfg.Tracing.Enabled, logger)
	if err != nil {
		return err
	}
	defer store.close()

	reg := metrics.NewRegistry()
	if store.poolStats != nil {
		registerPoolMetrics(reg, store.poolStats)
	}

	if store.partitions != nil {
		// Deferred after store.close, so it runs first and the pool is
		// still open while the last round finishes.
		stopPartitions := runInBackground(ctx, func(ctx context.Context) {
			store.partitions.Run(ctx, partitionInterval)
		})
		defer stopPartitions()
	}

	var rdb *redis.Client
	if cfg.Redis.URL != "" {
		rdb, err = openRedis(ctx, cfg.Redis.URL, cfg.Tracing.Enabled, reg, logger)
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

	// Clicks written straight to the database while Redis is down skip
	// visitor counting, which needs Redis anyway.
	directClicks := store.clicks
	visitorHasher, clickStore := setupVisitors(cfg.Analytics.UniqueVisitors, store.clicks, rdb, logger)
	store.clicks = clickStore

	recorder, stopClicks, err := startClickPipeline(cfg, store.clicks, directClicks, rdb, reg, logger)
	if err != nil {
		return err
	}
	// Deferred before the server starts, so it runs after the server has
	// stopped and no more clicks can arrive.
	defer stopClicks()

	routerOpts := httpapi.Options{
		Links:          links,
		Clicks:         recorder,
		Stats:          analytics.NewReader(store.clicks),
		Visitors:       visitorHasher,
		Checks:         store.checks,
		BaseURL:        cfg.BaseURL,
		Logger:         logger,
		HSTS:           cfg.IsProduction() && strings.HasPrefix(cfg.BaseURL, "https://"),
		TrustedProxies: cfg.RateLimit.TrustedProxies,
		Metrics:        metrics.NewHTTP(reg),
		Idempotency:    idempotency.NewMemory(),
		Tracing:        cfg.Tracing.Enabled,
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

	adminSrv, stopAdmin, err := newAdminServer(ctx, cfg, store, links, rdb, logger)
	if err != nil {
		return fmt.Errorf("admin panel: %w", err)
	}
	defer stopAdmin()
	if adminSrv != nil {
		servers = append(servers, namedServer{name: "admin", srv: adminSrv})
	}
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
