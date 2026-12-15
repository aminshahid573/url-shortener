package httpapi

import (
	"net/http"

	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
)

// spanName names server spans after the matched route, such as
// "GET /api/v1/links/{code}", which keeps span names low in cardinality.
// otelhttp calls it once before routing, when only the method is known, and
// again afterwards with the pattern the mux matched.
func spanName(_ string, r *http.Request) string {
	if r.Pattern != "" {
		return r.Pattern
	}
	return r.Method
}

// routeAttribute records the matched route on the server span. The route is
// only known once the mux has run, so this must sit directly in front of it.
func routeAttribute(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if r.Pattern != "" {
			trace.SpanFromContext(r.Context()).SetAttributes(semconv.HTTPRoute(r.Pattern))
		}
	})
}
