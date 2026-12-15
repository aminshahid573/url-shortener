package tracing

import (
	"context"
	"os"
	"testing"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestRedisHook(t *testing.T) {
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("TEST_REDIS_URL not set")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}

	recorder := tracetest.NewSpanRecorder()
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	t.Cleanup(func() { otel.SetTracerProvider(prev) })

	rdb := redis.NewClient(opts)
	t.Cleanup(func() { _ = rdb.Close() })
	rdb.AddHook(NewRedisHook(opts.Addr))

	// Without a parent span nothing is recorded.
	_ = rdb.Get(context.Background(), "tracing-test-missing").Err()
	if n := len(recorder.Ended()); n != 0 {
		t.Fatalf("%d spans recorded without a parent", n)
	}

	ctx, parent := Start(context.Background(), "parent")
	_ = rdb.Get(ctx, "tracing-test-missing").Err()
	_, _ = rdb.Pipelined(ctx, func(p redis.Pipeliner) error {
		p.Get(ctx, "a")
		p.Get(ctx, "b")
		p.Del(ctx, "c")
		return nil
	})
	parent.End()

	names := map[string]bool{}
	for _, s := range recorder.Ended() {
		names[s.Name()] = true
		if s.Name() == "redis get" && s.Status().Code != 0 {
			t.Errorf("a missing key must not mark the span as failed")
		}
		for _, a := range s.Attributes() {
			if a.Key == "db.statement" {
				t.Errorf("span %q records arguments", s.Name())
			}
		}
	}
	if !names["redis get"] || !names["redis pipeline"] {
		t.Fatalf("spans = %v", names)
	}
}
