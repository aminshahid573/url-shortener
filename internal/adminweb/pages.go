package adminweb

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aminshahid573/url-shortener/internal/admin"
	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/auth"
	"github.com/aminshahid573/url-shortener/internal/shortener"
)

const (
	pageSize      = 25
	dashboardDays = 14
	linkStatsDays = 30
)

// page is what every template receives.
type page struct {
	Title string
	Nav   string
	User  string
	CSRF  string
	Flash string
	Error string
	Data  any
}

func (s *server) page(r *http.Request, title, nav string, data any) page {
	sess := sessionFrom(r)
	return page{
		Title: title,
		Nav:   nav,
		User:  sess.Username,
		CSRF:  sess.CSRFToken,
		Flash: r.URL.Query().Get("flash"),
		Data:  data,
	}
}

func (s *server) render(w http.ResponseWriter, r *http.Request, status int, name string, p page) {
	t, ok := s.pages[name]
	if !ok {
		s.serverError(w, r, fmt.Errorf("unknown template %q", name))
		return
	}
	var b strings.Builder
	if err := t.ExecuteTemplate(&b, "layout", p); err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(b.String()))
}

func (s *server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.Logger.ErrorContext(r.Context(), "admin request failed", "path", r.URL.Path, "err", err)
	http.Error(w, "Something went wrong. The error has been logged.", http.StatusInternalServerError)
}

func (s *server) notFound(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusNotFound, "notfound", s.page(r, "Not found", "", nil))
}

// redirectWith sends the browser to path with a short message to show.
func redirectWith(w http.ResponseWriter, r *http.Request, path, flash string) {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	http.Redirect(w, r, path+sep+"flash="+urlEscape(flash), http.StatusSeeOther)
}

// Login

type loginData struct {
	Next     string
	Username string
}

func (s *server) loginPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "login", s.page(r, "Sign in", "", loginData{Next: safeNext(r.URL.Query().Get("next"))}))
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	next := safeNext(r.PostFormValue("next"))

	fail := func(status int, msg string) {
		p := s.page(r, "Sign in", "", loginData{Next: next, Username: username})
		p.Error = msg
		s.render(w, r, status, "login", p)
	}

	if s.LoginLimiter != nil {
		if ip := s.clientIP(r); ip != "" {
			d, err := s.LoginLimiter.Allow(r.Context(), "admin-login:"+ip, 1)
			if err == nil && !d.Allowed {
				w.Header().Set("Retry-After", itoa(int64(d.RetryAfter.Seconds())+1))
				fail(http.StatusTooManyRequests, "Too many sign-in attempts. Wait a few minutes and try again.")
				return
			}
		}
	}

	token, sess, err := s.Admin.Login(r.Context(), username, password)
	if errors.Is(err, admin.ErrInvalidCredentials) {
		_ = s.Admin.Audit(r.Context(), username, "login.failed", "", "", s.clientIP(r))
		fail(http.StatusUnauthorized, "Wrong username or password.")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	s.setCookie(w, token, sess.ExpiresAt)
	_ = s.Admin.Audit(r.Context(), sess.Username, "login", "", "", s.clientIP(r))
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		if err := s.Admin.Logout(r.Context(), c.Value); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	s.audit(r, "logout", "", "")
	s.clearCookie(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// safeNext only allows redirects to paths on this site, so the login form
// cannot be used to send people elsewhere.
func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return "/"
	}
	return next
}

// Dashboard

type checkResult struct {
	Name string
	OK   bool
}

type dashboardData struct {
	Overview Overview
	Checks   []checkResult
	Days     int
}

func (s *server) dashboard(w http.ResponseWriter, r *http.Request) {
	o, err := s.Insights.Overview(r.Context(), s.now().UTC(), dashboardDays)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	data := dashboardData{Overview: o, Days: dashboardDays}
	for _, name := range sortedKeys(s.Checks) {
		data.Checks = append(data.Checks, checkResult{Name: name, OK: s.Checks[name](r.Context()) == nil})
	}
	s.render(w, r, http.StatusOK, "dashboard", s.page(r, "Dashboard", "dashboard", data))
}

// Links

type linksData struct {
	Query string
	Links []shortener.Link
	Next  string
}

func (s *server) linksPage(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	after, err := shortener.DecodeCursor(r.URL.Query().Get("after"))
	if err != nil {
		after = shortener.Position{}
	}

	links, err := s.Insights.SearchLinks(r.Context(), q, after, pageSize+1)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	data := linksData{Query: q, Links: links}
	if len(links) > pageSize {
		data.Links = links[:pageSize]
		last := data.Links[pageSize-1]
		data.Next = shortener.EncodeCursor(shortener.Position{CreatedAt: last.CreatedAt, Code: last.Code})
	}
	s.render(w, r, http.StatusOK, "links", s.page(r, "Links", "links", data))
}

type linkData struct {
	Link     shortener.Link
	ShortURL string
	Stats    analytics.Stats
	Days     int
	Expired  bool
	Variants []variantRow
}

type variantRow struct {
	shortener.Variant
	// Share is the percentage of traffic the variant is meant to get, and
	// ClickShare the percentage of the variants' clicks it actually got.
	Share      int
	Clicks     int64
	ClickShare int
}

func variantRows(link shortener.Link, counts []analytics.VariantCount) []variantRow {
	total := 0
	for _, v := range link.Variants {
		total += v.Weight
	}
	byName := make(map[string]int64, len(counts))
	for _, c := range counts {
		byName[c.Variant] = c.Clicks
	}
	// Counts for variants that were since removed are left out.
	var clicks int64
	for _, v := range link.Variants {
		clicks += byName[v.Name]
	}
	rows := make([]variantRow, 0, len(link.Variants))
	for _, v := range link.Variants {
		row := variantRow{Variant: v, Share: percentOf(int64(v.Weight), int64(total)), Clicks: byName[v.Name]}
		row.ClickShare = percentOf(row.Clicks, clicks)
		rows = append(rows, row)
	}
	return rows
}

func percentOf(part, whole int64) int {
	if whole <= 0 {
		return 0
	}
	return int(math.Round(100 * float64(part) / float64(whole)))
}

func (s *server) linkPage(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	link, err := s.Links.Get(r.Context(), code)
	if errors.Is(err, shortener.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	stats, err := s.Stats.Stats(r.Context(), code, linkStatsDays)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	data := linkData{
		Link:     link,
		ShortURL: s.BaseURL + "/" + link.Code,
		Stats:    stats,
		Days:     linkStatsDays,
		Expired:  link.Expired(s.now()),
		Variants: variantRows(link, stats.Variants),
	}
	s.render(w, r, http.StatusOK, "link", s.page(r, link.Code, "links", data))
}

func (s *server) setDisabled(disabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		code := r.PathValue("code")
		if _, err := s.Links.Disable(r.Context(), code, disabled); err != nil {
			if errors.Is(err, shortener.ErrNotFound) {
				s.notFound(w, r)
				return
			}
			s.serverError(w, r, err)
			return
		}
		action, msg := "link.enable", "Link enabled."
		if disabled {
			action, msg = "link.disable", "Link disabled. It no longer redirects."
		}
		s.audit(r, action, code, strings.TrimSpace(r.PostFormValue("reason")))
		redirectWith(w, r, "/links/"+urlEscape(code), msg)
	}
}

func (s *server) deleteLink(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	if r.PostFormValue("confirm") != code {
		redirectWith(w, r, "/links/"+urlEscape(code), "Type the code to confirm deletion.")
		return
	}
	if err := s.Links.ForceDelete(r.Context(), code); err != nil {
		if errors.Is(err, shortener.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		s.serverError(w, r, err)
		return
	}
	s.audit(r, "link.delete", code, "")
	redirectWith(w, r, "/links", "Link "+code+" deleted.")
}

// API keys

type keysData struct {
	Keys     []auth.Key
	NewToken string
	NewKey   auth.Key
}

func (s *server) keysPage(w http.ResponseWriter, r *http.Request) {
	s.renderKeys(w, r, keysData{})
}

func (s *server) renderKeys(w http.ResponseWriter, r *http.Request, data keysData) {
	keys, err := s.Keys.List(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	// Newest first is more useful in a list that only grows.
	for i, j := 0, len(keys)-1; i < j; i, j = i+1, j-1 {
		keys[i], keys[j] = keys[j], keys[i]
	}
	data.Keys = keys
	s.render(w, r, http.StatusOK, "keys", s.page(r, "API keys", "keys", data))
}

func (s *server) createKey(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PostFormValue("name"))
	token, key, err := s.Keys.Issue(r.Context(), name)
	if err != nil {
		if name == "" || len(name) > 100 {
			redirectWith(w, r, "/keys", "Give the key a name of 1 to 100 characters.")
			return
		}
		s.serverError(w, r, err)
		return
	}
	s.audit(r, "key.create", key.ID, key.Name)
	// The token is shown once, in this response, and never stored.
	s.renderKeys(w, r, keysData{NewToken: token, NewKey: key})
}

func (s *server) revokeKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Keys.Revoke(r.Context(), id); err != nil {
		if errors.Is(err, auth.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		s.serverError(w, r, err)
		return
	}
	s.audit(r, "key.revoke", id, "")
	redirectWith(w, r, "/keys", "Key "+id+" revoked.")
}

// Audit log

type auditData struct {
	Entries []admin.AuditEntry
	Older   int64
}

func (s *server) auditPage(w http.ResponseWriter, r *http.Request) {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	entries, err := s.Admin.AuditLog(r.Context(), max(before, 0), pageSize+1)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	data := auditData{Entries: entries}
	if len(entries) > pageSize {
		data.Entries = entries[:pageSize]
		data.Older = data.Entries[pageSize-1].ID
	}
	s.render(w, r, http.StatusOK, "audit", s.page(r, "Audit log", "audit", data))
}

func timeAgo(now, t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return plural(int64(d/time.Minute), "minute") + " ago"
	case d < 24*time.Hour:
		return plural(int64(d/time.Hour), "hour") + " ago"
	case d < 30*24*time.Hour:
		return plural(int64(d/(24*time.Hour)), "day") + " ago"
	default:
		return t.Format("2 Jan 2006")
	}
}

func plural(n int64, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return itoa(n) + " " + unit + "s"
}
