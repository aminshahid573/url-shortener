package main

import (
	"log/slog"

	"github.com/redis/go-redis/v9"

	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/httpapi"
	"github.com/aminshahid573/url-shortener/internal/visitors"
)

// setupVisitors turns on unique visitor counting. With Redis the daily
// salts and the counts are shared by every replica; without it they live
// in the process.
func setupVisitors(enabled bool, clicks analytics.Store, rdb *redis.Client, logger *slog.Logger) (httpapi.VisitorHasher, analytics.Store) {
	if !enabled {
		return nil, clicks
	}
	if rdb == nil {
		return visitors.NewHasher(visitors.NewMemorySalts()),
			analytics.WithVisitors(clicks, visitors.NewMemoryCounter(), logger)
	}
	return visitors.NewHasher(visitors.NewRedisSalts(rdb, "")),
		analytics.WithVisitors(clicks, visitors.NewRedisCounter(rdb, ""), logger)
}
