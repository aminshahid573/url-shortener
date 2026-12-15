package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/aminshahid573/url-shortener/internal/shortener"
)

// LinkService is the subset of shortener.Service used by the HTTP layer.
type LinkService interface {
	Create(ctx context.Context, p shortener.CreateParams) (shortener.Link, error)
	Get(ctx context.Context, code string) (shortener.Link, error)
	Resolve(ctx context.Context, code string) (shortener.Link, error)
	Delete(ctx context.Context, code string) error
}

type linkHandler struct {
	links   LinkService
	baseURL string
	logger  *slog.Logger
}

type createLinkRequest struct {
	URL       string     `json:"url"`
	Alias     string     `json:"alias,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type linkResponse struct {
	Code      string     `json:"code"`
	ShortURL  string     `json:"short_url"`
	URL       string     `json:"url"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

func (h *linkHandler) toResponse(l shortener.Link) linkResponse {
	resp := linkResponse{
		Code:      l.Code,
		ShortURL:  h.baseURL + "/" + l.Code,
		URL:       l.URL,
		CreatedAt: l.CreatedAt,
	}
	if !l.ExpiresAt.IsZero() {
		exp := l.ExpiresAt
		resp.ExpiresAt = &exp
	}
	return resp
}

func (h *linkHandler) create(w http.ResponseWriter, r *http.Request) {
	var req createLinkRequest
	if err := decodeJSON(w, r, &req); err != nil {
		h.fail(w, r, err)
		return
	}

	params := shortener.CreateParams{URL: req.URL, Alias: req.Alias}
	if req.ExpiresAt != nil {
		params.ExpiresAt = *req.ExpiresAt
	}

	link, err := h.links.Create(r.Context(), params)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	resp := h.toResponse(link)
	w.Header().Set("Location", "/api/v1/links/"+link.Code)
	writeJSON(w, http.StatusCreated, resp)
}

func (h *linkHandler) get(w http.ResponseWriter, r *http.Request) {
	link, err := h.links.Get(r.Context(), r.PathValue("code"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.toResponse(link))
}

func (h *linkHandler) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.links.Delete(r.Context(), r.PathValue("code")); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *linkHandler) redirect(w http.ResponseWriter, r *http.Request) {
	link, err := h.links.Resolve(r.Context(), r.PathValue("code"))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	// Short links can be deleted or expire, so browsers must not cache the redirect.
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, link.URL, http.StatusFound)
}

func (h *linkHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	var (
		reqErr *requestError
		valErr *shortener.ValidationError
	)
	switch {
	case errors.As(err, &reqErr):
		writeError(w, reqErr.status, "bad_request", reqErr.message)
	case errors.As(err, &valErr):
		writeJSON(w, http.StatusUnprocessableEntity, errorBody{Error: errorDetail{
			Code:    "validation_failed",
			Message: valErr.Message,
			Field:   valErr.Field,
		}})
	case errors.Is(err, shortener.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "link not found")
	case errors.Is(err, shortener.ErrExpired):
		writeError(w, http.StatusGone, "expired", "link has expired")
	case errors.Is(err, shortener.ErrCodeTaken):
		writeError(w, http.StatusConflict, "alias_taken", "alias is already in use")
	case errors.Is(err, context.Canceled):
		// The client went away; nothing useful can be written.
	default:
		h.logger.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
	}
}
