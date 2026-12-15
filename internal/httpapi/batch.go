package httpapi

import (
	"context"
	"fmt"
	"net/http"

	"golang.org/x/sync/errgroup"

	"github.com/aminshahid573/url-shortener/internal/shortener"
)

const (
	MaxBatchSize     = 100
	batchConcurrency = 8
)

type batchCreateRequest struct {
	Links []createLinkRequest `json:"links"`
}

type batchItemResult struct {
	Index  int           `json:"index"`
	Status int           `json:"status"`
	Link   *linkResponse `json:"link,omitempty"`
	Error  *errorDetail  `json:"error,omitempty"`
}

type batchCreateResponse struct {
	Created int               `json:"created"`
	Failed  int               `json:"failed"`
	Results []batchItemResult `json:"results"`
}

// createBatch creates up to MaxBatchSize links in one request. Items are
// independent: each gets its own status, and one failure does not undo the
// others. The whole batch is charged against the rate limit, one unit per item.
func (h *linkHandler) createBatch(w http.ResponseWriter, r *http.Request) {
	var req batchCreateRequest
	if err := decodeJSONLimit(w, r, &req, maxBatchBodyBytes); err != nil {
		h.fail(w, r, err)
		return
	}
	if n := len(req.Links); n == 0 || n > MaxBatchSize {
		h.fail(w, r, &requestError{http.StatusBadRequest, fmt.Sprintf("links must contain between 1 and %d items", MaxBatchSize)})
		return
	}
	if h.limits != nil && !h.limits.admit(w, r, len(req.Links)) {
		return
	}

	owner := ownerID(r)
	results := make([]batchItemResult, len(req.Links))

	g, ctx := errgroup.WithContext(r.Context())
	g.SetLimit(batchConcurrency)
	for i, item := range req.Links {
		g.Go(func() error {
			results[i] = h.createOne(ctx, owner, i, item)
			// Item failures are reported per item, never as a group error.
			return nil
		})
	}
	_ = g.Wait()

	resp := batchCreateResponse{Results: results}
	for _, res := range results {
		if res.Error == nil {
			resp.Created++
		} else {
			resp.Failed++
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *linkHandler) createOne(ctx context.Context, owner string, index int, item createLinkRequest) batchItemResult {
	params := shortener.CreateParams{URL: item.URL, Alias: item.Alias, OwnerID: owner}
	if item.ExpiresAt != nil {
		params.ExpiresAt = *item.ExpiresAt
	}

	link, err := h.links.Create(ctx, params)
	if err != nil {
		status, detail, ok := classify(err)
		if !ok {
			h.logger.ErrorContext(ctx, "batch item failed", "index", index, "err", err)
		}
		return batchItemResult{Index: index, Status: status, Error: &detail}
	}
	resp := h.toResponse(link)
	return batchItemResult{Index: index, Status: http.StatusCreated, Link: &resp}
}
