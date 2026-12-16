// Package adminweb serves the admin panel: a small server-rendered web app
// for looking after links, API keys and administrators.
//
// It is meant to run on its own internal port, never the public one. Pages
// are plain HTML forms with no JavaScript, which keeps the Content Security
// Policy strict.
package adminweb

import (
	"context"
	"crypto/subtle"
	"embed"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/aminshahid573/url-shortener/internal/admin"
	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/auth"
	"github.com/aminshahid573/url-shortener/internal/httpapi"
	"github.com/aminshahid573/url-shortener/internal/ratelimit"
	"github.com/aminshahid573/url-shortener/internal/shortener"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

const cookieName = "urlshort_admin"

// Overview is the data behind the dashboard.
type Overview struct {
	Links         int64
	LinksLastDay  int64
	DisabledLinks int64
	ActiveKeys    int64
	ClicksToday   int64
	ClicksInRange int64
	Daily         []analytics.DailyCount
	TopLinks      []TopLink
}

type TopLink struct {
	Code   string
	URL    string
	Clicks int64
}

// Insights answers questions across all links, regardless of owner.
type Insights interface {
	Overview(ctx context.Context, now time.Time, days int) (Overview, error)
	SearchLinks(ctx context.Context, query string, after shortener.Position, limit int) ([]shortener.Link, error)
}

// Links is what the panel needs from the link service.
type Links interface {
	Get(ctx context.Context, code string) (shortener.Link, error)
	Disable(ctx context.Context, code string, disabled bool) (shortener.Link, error)
	ForceDelete(ctx context.Context, code string) error
}

type Stats interface {
	Stats(ctx context.Context, code string, days int) (analytics.Stats, error)
}

type Keys interface {
	Issue(ctx context.Context, name string) (string, auth.Key, error)
	List(ctx context.Context) ([]auth.Key, error)
	Revoke(ctx context.Context, id string) error
}

// Check reports whether a dependency is healthy, for the dashboard.
type Check func(ctx context.Context) error

type Options struct {
	Admin    *admin.Service
	Links    Links
	Stats    Stats
	Keys     Keys
	Insights Insights
	Checks   map[string]Check
	// LoginLimiter throttles login attempts per client IP.
	LoginLimiter ratelimit.Limiter
	// SecureCookie marks the session cookie Secure. Turn it off only for
	// plain HTTP during local development.
	SecureCookie   bool
	BaseURL        string
	TrustedProxies []netip.Prefix
	Logger         *slog.Logger
}

type server struct {
	Options
	pages map[string]*template.Template
	now   func() time.Time
}

func New(opts Options) (http.Handler, error) {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	pages, err := parseTemplates()
	if err != nil {
		return nil, err
	}
	s := &server{Options: opts, pages: pages, now: time.Now}

	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	mux.Handle("GET /static/", cacheFor(time.Hour, http.StripPrefix("/static/", http.FileServerFS(static))))
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)

	mux.Handle("POST /logout", s.authed(s.logout))
	mux.Handle("GET /{$}", s.authed(s.dashboard))
	mux.Handle("GET /links", s.authed(s.linksPage))
	mux.Handle("GET /links/{code}", s.authed(s.linkPage))
	mux.Handle("POST /links/{code}/disable", s.authed(s.setDisabled(true)))
	mux.Handle("POST /links/{code}/enable", s.authed(s.setDisabled(false)))
	mux.Handle("POST /links/{code}/delete", s.authed(s.deleteLink))
	mux.Handle("GET /keys", s.authed(s.keysPage))
	mux.Handle("POST /keys", s.authed(s.createKey))
	mux.Handle("POST /keys/{id}/revoke", s.authed(s.revokeKey))
	mux.Handle("GET /audit", s.authed(s.auditPage))
	mux.HandleFunc("/", s.notFound)

	return httpapi.Instrument(securityHeaders(sameOrigin(mux)), opts.Logger), nil
}

type ctxKey struct{}

func sessionFrom(r *http.Request) admin.Session {
	sess, _ := r.Context().Value(ctxKey{}).(admin.Session)
	return sess
}

// authed requires a valid session, and a matching CSRF token on POSTs.
func (s *server) authed(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var token string
		if c, err := r.Cookie(cookieName); err == nil {
			token = c.Value
		}
		sess, err := s.Admin.Authenticate(r.Context(), token)
		if err != nil {
			if !errors.Is(err, admin.ErrNotFound) && !errors.Is(err, admin.ErrSessionExpired) {
				s.serverError(w, r, err)
				return
			}
			s.clearCookie(w)
			next := "/"
			if r.Method == http.MethodGet {
				next = r.URL.RequestURI()
			}
			http.Redirect(w, r, "/login?next="+url.QueryEscape(next), http.StatusSeeOther)
			return
		}

		if r.Method == http.MethodPost {
			got := r.PostFormValue("csrf")
			if subtle.ConstantTimeCompare([]byte(got), []byte(sess.CSRFToken)) != 1 {
				http.Error(w, "invalid or missing CSRF token, reload the page and try again", http.StatusForbidden)
				return
			}
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, sess)))
	})
}

// sameOrigin rejects cross-site form posts. The session cookie is already
// SameSite=Strict and every form carries a CSRF token; this also covers the
// login form, which has no session yet.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			origin := r.Header.Get("Origin")
			if origin == "" {
				origin = r.Header.Get("Referer")
			}
			if origin != "" {
				u, err := url.Parse(origin)
				if err != nil || u.Host != r.Host {
					http.Error(w, "cross-origin request refused", http.StatusForbidden)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// No scripts at all, and nothing loaded from anywhere else.
		h.Set("Content-Security-Policy",
			"default-src 'none'; style-src 'self'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func cacheFor(d time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, max-age="+itoa(int64(d.Seconds())))
		next.ServeHTTP(w, r)
	})
}

func (s *server) setCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
		HttpOnly: true,
		Secure:   s.SecureCookie,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *server) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.SecureCookie,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *server) clientIP(r *http.Request) string {
	ip := httpapi.ClientIP(r, s.TrustedProxies)
	if !ip.IsValid() {
		return ""
	}
	return ip.String()
}

// audit records an admin action. A failure to write the audit log is logged
// but does not undo the action, which has already happened.
func (s *server) audit(r *http.Request, action, target, detail string) {
	actor := sessionFrom(r).Username
	if err := s.Admin.Audit(r.Context(), actor, action, target, detail, s.clientIP(r)); err != nil {
		s.Logger.ErrorContext(r.Context(), "write audit log", "action", action, "target", target, "err", err)
	}
}
