package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"

	"github.com/aminshahid573/url-shortener/internal/breaker"
	"github.com/aminshahid573/url-shortener/internal/tracing"
)

// openRedis connects to Redis with short timeouts and a circuit breaker.
// Redis only makes the service faster and shares state between replicas, so
// when it is down requests should skip it quickly rather than wait on it.
func openRedis(ctx context.Context, url string, traced bool, reg prometheus.Registerer, logger *slog.Logger) (*redis.Client, error) {
	opts, err := redis.ParseURL(url)
	if err != nil {
		// The parse error can include the URL, which may hold a password.
		return nil, errors.New("parse REDIS_URL: invalid format")
	}
	// Timeouts given in the URL (dial_timeout and so on) take precedence.
	if opts.DialTimeout == 0 {
		opts.DialTimeout = time.Second
	}
	if opts.ReadTimeout == 0 {
		opts.ReadTimeout = 500 * time.Millisecond
	}
	if opts.WriteTimeout == 0 {
		opts.WriteTimeout = 500 * time.Millisecond
	}
	if opts.PoolTimeout == 0 {
		opts.PoolTimeout = time.Second
	}
	if opts.DialerRetries == 0 {
		opts.DialerRetries = 2
	}
	if opts.MaxRetries == 0 {
		// One retry covers a connection dropped by a Redis restart; more just
		// delays the breaker from noticing an outage.
		opts.MaxRetries = 1
	}
	rdb := redis.NewClient(opts)

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rdb.Ping(pingCtx).Err(); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("ping redis: %w", err)
	}

	state := prometheus.NewGauge(prometheus.GaugeOpts{
		Namespace: "urlshort", Name: "redis_breaker_state",
		Help: "Redis circuit breaker state: 0 closed, 1 half-open, 2 open.",
	})
	b := breaker.New(breaker.Config{
		Threshold: 5,
		Cooldown:  5 * time.Second,
		OnStateChange: func(from, to breaker.State) {
			state.Set(float64(to))
			logger.Warn("redis circuit breaker changed state", "from", from.String(), "to", to.String())
		},
	})
	rdb.AddHook(breaker.NewRedisHook(b))
	if traced {
		// Added after the breaker so its spans also show rejected calls.
		rdb.AddHook(tracing.NewRedisHook(opts.Addr))
	}
	reg.MustRegister(state, prometheus.NewCounterFunc(prometheus.CounterOpts{
		Namespace: "urlshort", Name: "redis_breaker_rejected_total",
		Help: "Redis calls skipped because the circuit breaker was open.",
	}, func() float64 { return float64(b.Rejected()) }))

	return rdb, nil
}
