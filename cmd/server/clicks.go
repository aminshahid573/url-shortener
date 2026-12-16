package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"

	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/clickstream"
	"github.com/aminshahid573/url-shortener/internal/config"
	"github.com/aminshahid573/url-shortener/internal/httpapi"
)

type clickSink interface {
	httpapi.ClickRecorder
	Close(ctx context.Context) error
	Dropped() int64
	Bots() int64
}

// startClickPipeline picks how clicks reach storage. With Redis they go
// through a stream that every replica consumes from, which survives crashes
// and database outages. Without it they are buffered in process.
//
// direct is where the producer writes clicks when the stream is unavailable.
//
// The returned stop function flushes buffered clicks and then stops the
// consumer; call it after the HTTP server has shut down.
func startClickPipeline(cfg config.Config, store, direct analytics.Store, rdb *redis.Client, reg prometheus.Registerer, logger *slog.Logger) (clickSink, func(), error) {
	var (
		sink     clickSink
		stopRest = func() {}
	)

	if rdb == nil {
		sink = analytics.NewRecorder(store, analytics.RecorderConfig{
			BufferSize:    cfg.Analytics.BufferSize,
			BatchSize:     cfg.Analytics.BatchSize,
			FlushInterval: cfg.Analytics.FlushInterval,
		}, logger)
	} else {
		producer := clickstream.NewProducer(rdb, direct, clickstream.ProducerConfig{
			BufferSize: cfg.Analytics.BufferSize,
		}, logger)
		sink = producer

		consumer, err := clickstream.NewConsumer(rdb, store, clickstream.ConsumerConfig{
			Name:      consumerName(),
			BatchSize: int64(cfg.Analytics.BatchSize),
		}, logger)
		if err != nil {
			return nil, nil, fmt.Errorf("click consumer: %w", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := consumer.Run(ctx); err != nil {
				logger.Error("click consumer stopped", "err", err)
			}
		}()
		stopRest = func() {
			cancel()
			wg.Wait()
		}

		lag := func(pick func(length, pending int64) int64) func() float64 {
			return func() float64 {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				length, pending, err := consumer.Lag(ctx)
				if err != nil {
					return -1
				}
				return float64(pick(length, pending))
			}
		}
		reg.MustRegister(
			prometheus.NewGaugeFunc(prometheus.GaugeOpts{
				Namespace: "urlshort", Name: "click_stream_length",
				Help: "Clicks in the stream that have not been stored yet.",
			}, lag(func(length, _ int64) int64 { return length })),
			prometheus.NewGaugeFunc(prometheus.GaugeOpts{
				Namespace: "urlshort", Name: "click_stream_pending",
				Help: "Clicks delivered to a consumer but not acknowledged.",
			}, lag(func(_, pending int64) int64 { return pending })),
			prometheus.NewCounterFunc(prometheus.CounterOpts{
				Namespace: "urlshort", Name: "click_stream_fallback_total",
				Help: "Clicks written directly to the database because Redis was unavailable.",
			}, func() float64 { return float64(producer.Fallbacks()) }),
		)
	}

	reg.MustRegister(
		prometheus.NewCounterFunc(prometheus.CounterOpts{
			Namespace: "urlshort", Name: "clicks_dropped_total",
			Help: "Clicks discarded because the in-memory buffer was full.",
		}, func() float64 { return float64(sink.Dropped()) }),
		prometheus.NewCounterFunc(prometheus.CounterOpts{
			Namespace: "urlshort", Name: "bot_clicks_total",
			Help: "Redirects served to crawlers and link preview fetchers, which are not counted as clicks.",
		}, func() float64 { return float64(sink.Bots()) }),
	)

	stop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
		defer cancel()
		if err := sink.Close(ctx); err != nil {
			logger.Error("flush pending clicks", "err", err, "dropped", sink.Dropped())
		}
		stopRest()
	}
	return sink, stop, nil
}

// consumerName must be unique per process within the consumer group. In
// Kubernetes the hostname is the pod name.
func consumerName() string {
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}
	return fmt.Sprintf("%s-%d", host, os.Getpid())
}
