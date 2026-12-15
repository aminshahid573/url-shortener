package main

import (
	"context"
	"fmt"
	"log/slog"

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
}

func openStorage(ctx context.Context, cfg config.Database, logger *slog.Logger) (*storage, error) {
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
		links:  postgres.NewLinkStore(pool),
		clicks: postgres.NewClickStore(pool),
		keys:   postgres.NewKeyStore(pool),
		checks: map[string]httpapi.Check{"postgres": pool.Ping},
		close:  pool.Close,
	}, nil
}
