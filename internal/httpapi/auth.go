package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/aminshahid573/url-shortener/internal/auth"
)

// Authenticator verifies API keys.
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (auth.Key, error)
}

// requireAPIKey accepts requests carrying a valid "Authorization: Bearer <key>"
// header and stores the key in the request context.
func requireAPIKey(a Authenticator, logger *slog.Logger) middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := bearerToken(r.Header.Get("Authorization"))
			if !ok {
				w.Header().Set("WWW-Authenticate", `Bearer realm="api"`)
				writeError(w, http.StatusUnauthorized, "unauthorized", "missing API key")
				return
			}

			key, err := a.Authenticate(r.Context(), token)
			if errors.Is(err, auth.ErrInvalidKey) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="api", error="invalid_token"`)
				writeError(w, http.StatusUnauthorized, "unauthorized", "invalid API key")
				return
			}
			if err != nil {
				logger.ErrorContext(r.Context(), "authenticate request", "err", err)
				writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
				return
			}

			next.ServeHTTP(w, r.WithContext(auth.WithKey(r.Context(), key)))
		})
	}
}

func bearerToken(header string) (string, bool) {
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}
