package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/aminshahid573/url-shortener/internal/admin"
	"github.com/aminshahid573/url-shortener/internal/adminweb"
	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/auth"
	"github.com/aminshahid573/url-shortener/internal/config"
	"github.com/aminshahid573/url-shortener/internal/httpapi"
	"github.com/aminshahid573/url-shortener/internal/shortener"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
	"github.com/aminshahid573/url-shortener/internal/storage/postgres"
)

type storage struct {
	links  shortener.Repository
	clicks analytics.Store
	keys   auth.Store
	checks map[string]httpapi.Check
	close  func()
	// poolStats is set when a database pool is in use.
	poolStats func() *pgxpool.Stat
	// admin and insights back the admin panel, which needs PostgreSQL.
	admin    admin.Store
	insights adminweb.Insights
	// partitions maintains the monthly partitions of the clicks table.
	partitions *postgres.Partitions
}

// partitionInterval is how often click partitions are checked. Partitions
// are created months ahead, so this only needs to be often enough to
// apply retention promptly.
const partitionInterval = time.Hour

func openStorage(ctx context.Context, cfg config.Database, tracing bool, logger *slog.Logger) (*storage, error) {
	if cfg.URL == "" {
		logger.Warn("DATABASE_URL not set, using in-memory storage; data is lost on restart")
		return &storage{
			links:  memory.NewLinkStore(),
			clicks: memory.NewClickStore(),
			keys:   memory.NewKeyStore(),
			checks: map[string]httpapi.Check{},
			close:  func() {},
		}, nil
	}

	pool, err := postgres.Connect(ctx, postgres.PoolConfig{
		URL:      cfg.URL,
		MaxConns: int32(cfg.MaxConns), // validated to be at most 1000
		Tracing:  tracing,
	})
	if err != nil {
		return nil, fmt.Errorf("connect to postgres: %w", err)
	}

	if cfg.AutoMigrate {
		if err := postgres.Migrate(ctx, pool, logger); err != nil {
			pool.Close()
			return nil, fmt.Errorf("migrate: %w", err)
		}
	}

	return &storage{
		links:      postgres.NewLinkStore(pool),
		clicks:     postgres.NewClickStore(pool),
		keys:       postgres.NewKeyStore(pool),
		checks:     map[string]httpapi.Check{"postgres": pool.Ping},
		close:      pool.Close,
		poolStats:  pool.Stat,
		admin:      postgres.NewAdminStore(pool),
		insights:   postgres.NewInsights(pool),
		partitions: postgres.NewPartitions(pool, cfg.ClickRetentionMonths, logger),
	}, nil
}

func registerPoolMetrics(reg prometheus.Registerer, stat func() *pgxpool.Stat) {
	gauge := func(name, help string, value func(*pgxpool.Stat) float64) prometheus.Collector {
		return prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Namespace: "urlshort",
			Subsystem: "db_pool",
			Name:      name,
			Help:      help,
		}, func() float64 { return value(stat()) })
	}
	reg.MustRegister(
		gauge("acquired_conns", "Connections currently in use.", func(s *pgxpool.Stat) float64 { return float64(s.AcquiredConns()) }),
		gauge("idle_conns", "Idle connections.", func(s *pgxpool.Stat) float64 { return float64(s.IdleConns()) }),
		gauge("total_conns", "Open connections.", func(s *pgxpool.Stat) float64 { return float64(s.TotalConns()) }),
		gauge("max_conns", "Maximum pool size.", func(s *pgxpool.Stat) float64 { return float64(s.MaxConns()) }),
	)
	reg.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{
		Namespace: "urlshort",
		Subsystem: "db_pool",
		Name:      "acquire_wait_seconds_total",
		Help:      "Total time spent waiting for a connection.",
	}, func() float64 { return stat().AcquireDuration().Seconds() }))
}
