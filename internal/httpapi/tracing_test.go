package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestTracingSpans(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	prevProvider, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(prevProvider)
		otel.SetTextMapPropagator(prevProp)
	})

	h := newTestRouter(t, func(o *Options) { o.Tracing = true })
	do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com","alias":"traced"}`)

	req := httptest.NewRequest(http.MethodGet, "/traced", nil)
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	h.ServeHTTP(httptest.NewRecorder(), req)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/healthz", nil))

	spans := recorder.Ended()
	names := make(map[string]bool)
	for _, s := range spans {
		names[s.Name()] = true
	}
	if !names["POST /api/v1/links"] || !names["GET /{code}"] {
		t.Fatalf("span names = %v, want route patterns", names)
	}
	if len(spans) != 2 {
		t.Fatalf("got %d spans, want 2 (health checks are not traced)", len(spans))
	}

	for _, s := range spans {
		if s.Name() != "GET /{code}" {
			continue
		}
		var route string
		for _, a := range s.Attributes() {
			if a.Key == "http.route" {
				route = a.Value.AsString()
			}
		}
		if route != "GET /{code}" {
			t.Errorf("http.route = %q", route)
		}
		if got := s.Parent().TraceID().String(); got != "4bf92f3577b34da6a3ce929d0e0e4736" {
			t.Errorf("redirect span did not continue the incoming trace: parent trace %s", got)
		}
	}
}
