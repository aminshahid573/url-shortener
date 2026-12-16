package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/aminshahid573/url-shortener/internal/shortener"
)

type listLinksResponse struct {
	Links      []linkResponse `json:"links"`
	NextCursor string         `json:"next_cursor,omitempty"`
}

func (h *linkHandler) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	limit := shortener.DefaultPageSize
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > shortener.MaxPageSize {
			h.fail(w, r, &requestError{http.StatusBadRequest, fmt.Sprintf("limit must be between 1 and %d", shortener.MaxPageSize)})
			return
		}
		limit = n
	}

	page, err := h.links.List(r.Context(), ownerID(r), q.Get("cursor"), limit)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	resp := listLinksResponse{Links: make([]linkResponse, 0, len(page.Links)), NextCursor: page.Next}
	for _, l := range page.Links {
		resp.Links = append(resp.Links, h.toResponse(l))
	}
	writeJSON(w, http.StatusOK, resp)
}

// optionalTime tells apart a field that is missing, set to null, or set to a time.
type optionalTime struct {
	set   bool
	value *time.Time
}

func (o *optionalTime) UnmarshalJSON(b []byte) error {
	o.set = true
	if bytes.Equal(b, []byte("null")) {
		o.value = nil
		return nil
	}
	var t time.Time
	if err := json.Unmarshal(b, &t); err != nil {
		return err
	}
	o.value = &t
	return nil
}

// optionalVariants tells apart a missing variants field from one that is
// null or a list.
type optionalVariants struct {
	set   bool
	value []variant
}

func (o *optionalVariants) UnmarshalJSON(b []byte) error {
	o.set = true
	return json.Unmarshal(b, &o.value)
}

type updateLinkRequest struct {
	URL       *string          `json:"url"`
	Variants  optionalVariants `json:"variants"`
	ExpiresAt optionalTime     `json:"expires_at"`
}

// update applies a JSON merge patch style update: omitted fields are kept,
// "expires_at": null removes the expiry and "variants": null (or an empty
// list) turns a split link back into an ordinary one.
func (h *linkHandler) update(w http.ResponseWriter, r *http.Request) {
	var req updateLinkRequest
	if err := decodeJSON(w, r, &req); err != nil {
		h.fail(w, r, err)
		return
	}

	u := shortener.Update{URL: req.URL}
	if req.Variants.set {
		vs := toVariants(req.Variants.value)
		if vs == nil {
			vs = []shortener.Variant{}
		}
		u.Variants = &vs
	}
	if req.ExpiresAt.set {
		if req.ExpiresAt.value == nil {
			u.ClearExpiry = true
		} else {
			u.ExpiresAt = req.ExpiresAt.value
		}
	}

	link, err := h.links.Update(r.Context(), ownerID(r), r.PathValue("code"), u)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.toResponse(link))
}
