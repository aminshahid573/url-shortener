package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/aminshahid573/url-shortener/internal/breaker"
	"github.com/aminshahid573/url-shortener/internal/idempotency"
)

const (
	idempotencyHeader = "Idempotency-Key"
	maxIdempotencyKey = 255
	// idempotencyLockTTL bounds how long a crashed request blocks retries.
	idempotencyLockTTL = time.Minute
	idempotencyTTL     = 24 * time.Hour
)

// idempotent makes POST requests safe to retry. The first request carrying a
// given Idempotency-Key runs normally and its response is stored; repeats
// get the stored response back without running again. Requests without the
// header are not affected.
//
// The middleware must run after authentication, because keys are scoped to
// the caller.
func idempotent(store idempotency.Store, logger *slog.Logger) middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get(idempotencyHeader)
			if key == "" {
				next.ServeHTTP(w, r)
				return
			}
			if len(key) > maxIdempotencyKey || !printableASCII(key) {
				writeError(w, http.StatusBadRequest, "bad_request", "Idempotency-Key must be 1 to 255 printable ASCII characters")
				return
			}

			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBatchBodyBytes))
			if err != nil {
				var maxErr *http.MaxBytesError
				if errors.As(err, &maxErr) {
					writeError(w, http.StatusRequestEntityTooLarge, "bad_request", "request body is too large")
					return
				}
				writeError(w, http.StatusBadRequest, "bad_request", "could not read request body")
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))

			scope := idempotency.Scope(ownerID(r), r.Method, r.URL.Path, key)
			fingerprint := idempotency.Fingerprint(body)

			existing, claimed, err := store.Begin(r.Context(), scope, fingerprint, idempotencyLockTTL)
			if err != nil {
				// Without the store we cannot promise exactly-once, and running
				// the request anyway could create duplicates.
				if !errors.Is(err, breaker.ErrOpen) {
					logger.ErrorContext(r.Context(), "idempotency store unavailable", "err", err)
				}
				writeError(w, http.StatusServiceUnavailable, "unavailable", "idempotency check failed, retry later")
				return
			}

			if !claimed {
				switch {
				case existing.Fingerprint != fingerprint:
					writeError(w, http.StatusUnprocessableEntity, "idempotency_key_reused",
						"Idempotency-Key was already used with a different request body")
				case existing.State == idempotency.StateInProgress:
					w.Header().Set("Retry-After", "1")
					writeError(w, http.StatusConflict, "request_in_progress",
						"a request with this Idempotency-Key is still being processed")
				default:
					replay(w, existing)
				}
				return
			}

			capture := &captureWriter{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(capture, r)

			// Detach from the request so the outcome is recorded even if the
			// client hangs up right after the response is written.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
			defer cancel()

			if capture.status >= 500 {
				// Server errors are not final: let the client retry.
				if err := store.Release(ctx, scope); err != nil {
					logger.WarnContext(ctx, "release idempotency key", "err", err)
				}
				return
			}
			rec := idempotency.Record{
				Fingerprint: fingerprint,
				Status:      capture.status,
				ContentType: capture.Header().Get("Content-Type"),
				Location:    capture.Header().Get("Location"),
				Body:        capture.buf.Bytes(),
			}
			if err := store.Complete(ctx, scope, rec, idempotencyTTL); err != nil {
				logger.WarnContext(ctx, "store idempotent response", "err", err)
			}
		})
	}
}

func replay(w http.ResponseWriter, rec idempotency.Record) {
	h := w.Header()
	if rec.ContentType != "" {
		h.Set("Content-Type", rec.ContentType)
	}
	if rec.Location != "" {
		h.Set("Location", rec.Location)
	}
	h.Set("Idempotent-Replayed", "true")
	w.WriteHeader(rec.Status)
	_, _ = w.Write(rec.Body)
}

func printableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// captureWriter passes the response through while keeping a copy.
type captureWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	buf         bytes.Buffer
}

func (c *captureWriter) WriteHeader(code int) {
	if !c.wroteHeader {
		c.status = code
		c.wroteHeader = true
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *captureWriter) Write(b []byte) (int, error) {
	c.wroteHeader = true
	c.buf.Write(b)
	return c.ResponseWriter.Write(b)
}

func (c *captureWriter) Unwrap() http.ResponseWriter {
	return c.ResponseWriter
}
