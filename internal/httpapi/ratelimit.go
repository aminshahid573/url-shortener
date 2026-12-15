package httpapi

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/aminshahid573/url-shortener/internal/auth"
	"github.com/aminshahid573/url-shortener/internal/breaker"
	"github.com/aminshahid573/url-shortener/internal/ratelimit"
)

// limitGate charges requests against a rate limit. Authenticated requests
// are limited per API key, others per client IP. If the limiter itself fails
// the request is let through, so a broken limiter backend does not take the
// API down with it.
type limitGate struct {
	limiter ratelimit.Limiter
	ips     clientIP
	logger  *slog.Logger
}

// admit spends cost units of the caller's quota. When the quota is exhausted
// it writes a 429 response and returns false.
func (g *limitGate) admit(w http.ResponseWriter, r *http.Request, cost int) bool {
	var key string
	if k, ok := auth.FromContext(r.Context()); ok {
		key = "key:" + k.ID
	} else if ip := g.ips.resolve(r); ip.IsValid() {
		key = "ip:" + ip.String()
	} else {
		return true
	}

	d, err := g.limiter.Allow(r.Context(), key, cost)
	if err != nil {
		// An open breaker has already been logged when it tripped.
		if !errors.Is(err, breaker.ErrOpen) {
			g.logger.WarnContext(r.Context(), "rate limiter unavailable", "err", err)
		}
		return true
	}

	h := w.Header()
	h.Set("RateLimit-Limit", strconv.Itoa(d.Limit))
	h.Set("RateLimit-Remaining", strconv.Itoa(d.Remaining))
	h.Set("RateLimit-Reset", seconds(d.Reset))

	switch {
	case d.Allowed:
		return true
	case d.RetryAfter < 0:
		writeError(w, http.StatusTooManyRequests, "rate_limited",
			fmt.Sprintf("request needs %d units but the limit is %d per window", cost, d.Limit))
	default:
		h.Set("Retry-After", seconds(d.RetryAfter))
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, slow down")
	}
	return false
}

func (g *limitGate) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.admit(w, r, 1) {
			next.ServeHTTP(w, r)
		}
	})
}

func seconds(d time.Duration) string {
	return strconv.Itoa(int(math.Ceil(d.Seconds())))
}
