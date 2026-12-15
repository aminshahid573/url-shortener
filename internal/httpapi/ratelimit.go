package httpapi

import (
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/aminshahid573/url-shortener/internal/ratelimit"
)

// rateLimit rejects requests from clients that exceed the limiter's quota.
// If the limiter itself fails the request is let through, so a broken
// limiter backend does not take the API down with it.
func rateLimit(limiter ratelimit.Limiter, ips clientIP, logger *slog.Logger) middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := ips.resolve(r)
			if !ip.IsValid() {
				next.ServeHTTP(w, r)
				return
			}

			d, err := limiter.Allow(r.Context(), ip.String())
			if err != nil {
				logger.WarnContext(r.Context(), "rate limiter unavailable", "err", err)
				next.ServeHTTP(w, r)
				return
			}

			h := w.Header()
			h.Set("RateLimit-Limit", strconv.Itoa(d.Limit))
			h.Set("RateLimit-Remaining", strconv.Itoa(d.Remaining))
			h.Set("RateLimit-Reset", seconds(d.Reset))

			if !d.Allowed {
				h.Set("Retry-After", seconds(d.RetryAfter))
				writeError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, slow down")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func seconds(d time.Duration) string {
	return strconv.Itoa(int(math.Ceil(d.Seconds())))
}
