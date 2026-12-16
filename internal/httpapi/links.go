package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/auth"
	"github.com/aminshahid573/url-shortener/internal/shortener"
)

// LinkService is the subset of shortener.Service used by the HTTP layer.
type LinkService interface {
	Create(ctx context.Context, p shortener.CreateParams) (shortener.Link, error)
	GetOwned(ctx context.Context, ownerID, code string) (shortener.Link, error)
	Resolve(ctx context.Context, code string) (shortener.Link, error)
	Update(ctx context.Context, ownerID, code string, u shortener.Update) (shortener.Link, error)
	Delete(ctx context.Context, ownerID, code string) error
	List(ctx context.Context, ownerID, cursor string, limit int) (shortener.Page, error)
}

// ownerID returns the authenticated key's ID, or empty when authentication is off.
func ownerID(r *http.Request) string {
	if k, ok := auth.FromContext(r.Context()); ok {
		return k.ID
	}
	return ""
}

// ClickRecorder receives a click for every successful redirect. It must not block.
type ClickRecorder interface {
	Record(c analytics.Click)
}

// VisitorHasher turns the client behind a request into an anonymous ID that
// is used to count unique visitors.
type VisitorHasher interface {
	ID(ctx context.Context, code string, addr netip.Addr, userAgent string, at time.Time) (string, error)
}

// StatsReader returns click statistics for a link.
type StatsReader interface {
	Stats(ctx context.Context, code string, days int) (analytics.Stats, error)
}

type linkHandler struct {
	links       LinkService
	limits      *limitGate
	clicks      ClickRecorder
	visitors    VisitorHasher
	ips         clientIP
	statsReader StatsReader
	baseURL     string
	logger      *slog.Logger
	now         func() time.Time
}

type createLinkRequest struct {
	URL       string     `json:"url"`
	Variants  []variant  `json:"variants,omitempty"`
	Alias     string     `json:"alias,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// params turns a create request into service parameters.
func (req createLinkRequest) params(owner string) shortener.CreateParams {
	p := shortener.CreateParams{URL: req.URL, Variants: toVariants(req.Variants), Alias: req.Alias, OwnerID: owner}
	if req.ExpiresAt != nil {
		p.ExpiresAt = *req.ExpiresAt
	}
	return p
}

type variant struct {
	Name   string `json:"name,omitempty"`
	URL    string `json:"url"`
	Weight int    `json:"weight,omitempty"`
}

func toVariants(in []variant) []shortener.Variant {
	if in == nil {
		return nil
	}
	out := make([]shortener.Variant, len(in))
	for i, v := range in {
		out[i] = shortener.Variant(v)
	}
	return out
}

type linkResponse struct {
	Code       string     `json:"code"`
	ShortURL   string     `json:"short_url"`
	URL        string     `json:"url"`
	Variants   []variant  `json:"variants,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	DisabledAt *time.Time `json:"disabled_at,omitempty"`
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
	if l.Disabled() {
		dis := l.DisabledAt
		resp.DisabledAt = &dis
	}
	for _, v := range l.Variants {
		resp.Variants = append(resp.Variants, variant(v))
	}
	return resp
}

func (h *linkHandler) create(w http.ResponseWriter, r *http.Request) {
	var req createLinkRequest
	if err := decodeJSON(w, r, &req); err != nil {
		h.fail(w, r, err)
		return
	}

	link, err := h.links.Create(r.Context(), req.params(ownerID(r)))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	resp := h.toResponse(link)
	w.Header().Set("Location", "/api/v1/links/"+link.Code)
	writeJSON(w, http.StatusCreated, resp)
}

func (h *linkHandler) get(w http.ResponseWriter, r *http.Request) {
	link, err := h.links.GetOwned(r.Context(), ownerID(r), r.PathValue("code"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.toResponse(link))
}

func (h *linkHandler) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.links.Delete(r.Context(), ownerID(r), r.PathValue("code")); err != nil {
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

	device, bot := analytics.ClassifyUserAgent(r.UserAgent())
	now := h.now().UTC()

	var visitor string
	if h.visitors != nil && !bot {
		// Without an ID the click is still counted, just not as a unique
		// visitor. The redirect must not wait on or fail because of that.
		if id, err := h.visitors.ID(r.Context(), link.Code, h.ips.resolve(r), r.UserAgent(), now); err == nil {
			visitor = id
		}
	}

	dest, variantName := link.URL, ""
	if v, ok := link.PickVariant(variantRoll(visitor)); ok {
		dest, variantName = v.URL, v.Name
	}

	if h.clicks != nil && r.Method == http.MethodGet {
		h.clicks.Record(analytics.Click{
			Code:     link.Code,
			At:       now,
			Referrer: referrerHost(r.Referer()),
			Device:   device,
			Bot:      bot,
			Visitor:  visitor,
			Variant:  variantName,
		})
	}

	// Short links can be deleted or expire, and split links send people to
	// different places, so browsers must not cache the redirect.
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, dest, http.StatusFound)
}

// variantRoll decides which variant of a split link a visitor gets. A
// visitor ID is already a uniformly distributed hash, so using it keeps a
// visitor on the same variant for the day; without one the roll is random.
func variantRoll(visitor string) uint64 {
	if n, err := strconv.ParseUint(visitor, 16, 64); err == nil {
		return n
	}
	return rand.Uint64()
}

func referrerHost(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

const defaultStatsDays = 30

type dailyClicks struct {
	Date   string `json:"date"`
	Clicks int64  `json:"clicks"`
	// Visitors is left out when unique visitors are not being counted.
	Visitors *int64 `json:"visitors,omitempty"`
}

type referrerClicks struct {
	Referrer string `json:"referrer"`
	Clicks   int64  `json:"clicks"`
}

type deviceClicks struct {
	Device string `json:"device"`
	Clicks int64  `json:"clicks"`
}

type variantClicks struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Weight int    `json:"weight"`
	Clicks int64  `json:"clicks"`
}

type statsResponse struct {
	Code          string           `json:"code"`
	TotalClicks   int64            `json:"total_clicks"`
	LastClickedAt *time.Time       `json:"last_clicked_at,omitempty"`
	Daily         []dailyClicks    `json:"daily"`
	TopReferrers  []referrerClicks `json:"top_referrers"`
	Devices       []deviceClicks   `json:"devices"`
	// Variants is set for split links. Clicks are counted by variant name,
	// so a variant keeps its count when its URL or weight changes.
	Variants []variantClicks `json:"variants,omitempty"`
}

func (h *linkHandler) getStats(w http.ResponseWriter, r *http.Request) {
	days := defaultStatsDays
	if raw := r.URL.Query().Get("days"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > analytics.MaxDays {
			h.fail(w, r, &requestError{http.StatusBadRequest, fmt.Sprintf("days must be between 1 and %d", analytics.MaxDays)})
			return
		}
		days = n
	}

	link, err := h.links.GetOwned(r.Context(), ownerID(r), r.PathValue("code"))
	if err != nil {
		h.fail(w, r, err)
		return
	}

	st, err := h.statsReader.Stats(r.Context(), link.Code, days)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	resp := statsResponse{
		Code:         link.Code,
		TotalClicks:  st.Total,
		Daily:        make([]dailyClicks, 0, len(st.Daily)),
		TopReferrers: make([]referrerClicks, 0, len(st.TopReferrers)),
		Devices:      make([]deviceClicks, 0, len(st.Devices)),
	}
	for _, d := range st.Devices {
		resp.Devices = append(resp.Devices, deviceClicks{Device: d.Device, Clicks: d.Clicks})
	}
	if len(link.Variants) > 0 {
		byName := make(map[string]int64, len(st.Variants))
		for _, v := range st.Variants {
			byName[v.Variant] = v.Clicks
		}
		for _, v := range link.Variants {
			resp.Variants = append(resp.Variants, variantClicks{Name: v.Name, URL: v.URL, Weight: v.Weight, Clicks: byName[v.Name]})
		}
	}
	if !st.LastClickAt.IsZero() {
		last := st.LastClickAt.UTC()
		resp.LastClickedAt = &last
	}
	for _, d := range st.Daily {
		day := dailyClicks{Date: d.Date.Format(time.DateOnly), Clicks: d.Clicks}
		if st.HasVisitors {
			day.Visitors = &d.Visitors
		}
		resp.Daily = append(resp.Daily, day)
	}
	for _, ref := range st.TopReferrers {
		name := ref.Referrer
		if name == "" {
			name = "(direct)"
		}
		resp.TopReferrers = append(resp.TopReferrers, referrerClicks{Referrer: name, Clicks: ref.Clicks})
	}
	writeJSON(w, http.StatusOK, resp)
}

// classify maps an error to an HTTP status and response body. ok is false
// for unexpected errors, which the caller should log.
func classify(err error) (status int, detail errorDetail, ok bool) {
	var (
		reqErr *requestError
		valErr *shortener.ValidationError
	)
	switch {
	case errors.As(err, &reqErr):
		return reqErr.status, errorDetail{Code: "bad_request", Message: reqErr.message}, true
	case errors.As(err, &valErr):
		return http.StatusUnprocessableEntity, errorDetail{Code: "validation_failed", Message: valErr.Message, Field: valErr.Field}, true
	case errors.Is(err, shortener.ErrInvalidCursor):
		return http.StatusBadRequest, errorDetail{Code: "bad_request", Message: "invalid cursor"}, true
	case errors.Is(err, shortener.ErrNotFound):
		return http.StatusNotFound, errorDetail{Code: "not_found", Message: "link not found"}, true
	case errors.Is(err, shortener.ErrExpired):
		return http.StatusGone, errorDetail{Code: "expired", Message: "link has expired"}, true
	case errors.Is(err, shortener.ErrDisabled):
		return http.StatusGone, errorDetail{Code: "link_disabled", Message: "link has been disabled"}, true
	case errors.Is(err, shortener.ErrCodeTaken):
		return http.StatusConflict, errorDetail{Code: "alias_taken", Message: "alias is already in use"}, true
	default:
		return http.StatusInternalServerError, errorDetail{Code: "internal_error", Message: "internal server error"}, false
	}
}

func (h *linkHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.Canceled) {
		// The client went away; nothing useful can be written.
		return
	}
	status, detail, ok := classify(err)
	if !ok {
		h.logger.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	}
	writeJSON(w, status, errorBody{Error: detail})
}
