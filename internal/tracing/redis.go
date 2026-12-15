package tracing

import (
	"context"
	"errors"
	"net"
	"strings"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
)

// RedisHook creates a client span for every Redis command and pipeline. Only
// command names are recorded, never arguments, which can hold user data.
type RedisHook struct {
	addr string
}

func NewRedisHook(addr string) RedisHook {
	return RedisHook{addr: addr}
}

func (h RedisHook) DialHook(next redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		return next(ctx, network, addr)
	}
}

func (h RedisHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if !trace.SpanFromContext(ctx).SpanContext().IsValid() {
			// Background work without a parent trace would only add noise.
			return next(ctx, cmd)
		}
		ctx, span := Tracer().Start(ctx, "redis "+cmd.Name(),
			trace.WithSpanKind(trace.SpanKindClient),
			trace.WithAttributes(h.attrs(cmd.Name())...),
		)
		defer span.End()

		err := next(ctx, cmd)
		if err != nil && !errors.Is(err, redis.Nil) {
			RecordError(span, err)
		}
		return err
	}
}

func (h RedisHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		if !trace.SpanFromContext(ctx).SpanContext().IsValid() {
			return next(ctx, cmds)
		}
		names := make([]string, 0, len(cmds))
		seen := make(map[string]struct{}, len(cmds))
		for _, c := range cmds {
			if _, ok := seen[c.Name()]; !ok {
				seen[c.Name()] = struct{}{}
				names = append(names, c.Name())
			}
		}

		ctx, span := Tracer().Start(ctx, "redis pipeline",
			trace.WithSpanKind(trace.SpanKindClient),
			trace.WithAttributes(h.attrs(strings.Join(names, " "))...),
			trace.WithAttributes(attribute.Int("db.redis.pipeline_length", len(cmds))),
		)
		defer span.End()

		err := next(ctx, cmds)
		if err != nil && !errors.Is(err, redis.Nil) {
			RecordError(span, err)
		}
		return err
	}
}

func (h RedisHook) attrs(operation string) []attribute.KeyValue {
	return []attribute.KeyValue{
		semconv.DBSystemRedis,
		semconv.DBOperationName(operation),
		semconv.ServerAddress(h.addr),
	}
}
