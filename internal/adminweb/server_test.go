package adminweb

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aminshahid573/url-shortener/internal/admin"
	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/auth"
	"github.com/aminshahid573/url-shortener/internal/ratelimit"
	"github.com/aminshahid573/url-shortener/internal/shortener"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
	"github.com/aminshahid573/url-shortener/internal/visitors"
)

// fakeInsights serves the dashboard and search from the in-memory stores.
type fakeInsights struct {
	links *shortener.Service
	codes *[]string
}

func (f fakeInsights) Overview(_ context.Context, now time.Time, days int) (Overview, error) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	return Overview{
		Links:    int64(len(*f.codes)),
		Daily:    analytics.FillDays([]analytics.DailyCount{{Date: today, Clicks: 7}}, today.AddDate(0, 0, -(days-1)), days),
		TopLinks: []TopLink{{Code: "first", URL: "https://example.com/1", Clicks: 7}},
	}, nil
}

func (f fakeInsights) SearchLinks(ctx context.Context, q string, _ shortener.Position, _ int) ([]shortener.Link, error) {
	var out []shortener.Link
	for _, c := range *f.codes {
		l, err := f.links.Get(ctx, c)
		if err != nil {
			continue
		}
		if q == "" || strings.Contains(l.Code, q) || strings.Contains(l.URL, q) {
			out = append(out, l)
		}
	}
	return out, nil
}

type harness struct {
	t       *testing.T
	h       http.Handler
	admin   *admin.Service
	links   *shortener.Service
	keys    *auth.Service
	cookies map[string]*http.Cookie
}

func newHarness(t *testing.T, opts ...func(*Options)) *harness {
	t.Helper()
	adminSvc, err := admin.NewService(memory.NewAdminStore())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adminSvc.CreateUser(context.Background(), "shahid", "a very long password"); err != nil {
		t.Fatal(err)
	}

	linkSvc := shortener.NewService(memory.NewLinkStore())
	codes := []string{}
	for i, u := range []string{"https://example.com/1", "https://golang.org"} {
		alias := []string{"first", "second"}[i]
		if _, err := linkSvc.Create(context.Background(), shortener.CreateParams{URL: u, Alias: alias, OwnerID: "k1"}); err != nil {
			t.Fatal(err)
		}
		codes = append(codes, alias)
	}
	keySvc := auth.NewService(memory.NewKeyStore())

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	clicks := analytics.WithVisitors(memory.NewClickStore(), visitors.NewMemoryCounter(), logger)
	now := time.Now().UTC()
	if err := clicks.SaveClicks(context.Background(), []analytics.Click{
		{Code: "second", At: now, Visitor: "a"},
		{Code: "second", At: now, Visitor: "a"},
		{Code: "second", At: now, Visitor: "b"},
	}); err != nil {
		t.Fatal(err)
	}

	o := Options{
		Admin:    adminSvc,
		Links:    linkSvc,
		Stats:    analytics.NewReader(clicks),
		Keys:     keySvc,
		Insights: fakeInsights{links: linkSvc, codes: &codes},
		Checks:   map[string]Check{"postgres": func(context.Context) error { return nil }},
		BaseURL:  "https://sho.rt",
		Logger:   logger,
	}
	for _, fn := range opts {
		fn(&o)
	}
	h, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, h: h, admin: adminSvc, links: linkSvc, keys: keySvc, cookies: map[string]*http.Cookie{}}
}

func (hs *harness) do(method, path string, form url.Values) *httptest.ResponseRecorder {
	hs.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, "http://admin.local"+path, body)
	req.RemoteAddr = "192.0.2.10:1234"
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, c := range hs.cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	hs.h.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(hs.cookies, c.Name)
		} else {
			hs.cookies[c.Name] = c
		}
	}
	return rec
}

func (hs *harness) login() string {
	hs.t.Helper()
	rec := hs.do(http.MethodPost, "/login", url.Values{"username": {"shahid"}, "password": {"a very long password"}, "next": {"/"}})
	if rec.Code != http.StatusSeeOther {
		hs.t.Fatalf("login: status %d: %s", rec.Code, rec.Body)
	}
	page := hs.do(http.MethodGet, "/", nil)
	m := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(page.Body.String())
	if m == nil {
		hs.t.Fatal("no CSRF token on the dashboard")
	}
	return m[1]
}

func TestRequiresLogin(t *testing.T) {
	hs := newHarness(t)
	for _, path := range []string{"/", "/links", "/links/first", "/keys", "/audit"} {
		rec := hs.do(http.MethodGet, path, nil)
		if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login?next=") {
			t.Errorf("GET %s without a session: %d %s", path, rec.Code, rec.Header().Get("Location"))
		}
	}
	if rec := hs.do(http.MethodGet, "/login", nil); rec.Code != http.StatusOK {
		t.Fatalf("login page: %d", rec.Code)
	}
}

func TestLoginFlowAndHeaders(t *testing.T) {
	hs := newHarness(t, func(o *Options) { o.SecureCookie = true })

	rec := hs.do(http.MethodPost, "/login", url.Values{"username": {"shahid"}, "password": {"wrong password!!"}})
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Wrong username or password") {
		t.Fatalf("bad password: %d", rec.Code)
	}

	rec = hs.do(http.MethodPost, "/login", url.Values{"username": {"shahid"}, "password": {"a very long password"}, "next": {"//evil.example/"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("open redirect not blocked: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	c := hs.cookies[cookieName]
	if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie = %+v", c)
	}

	page := hs.do(http.MethodGet, "/", nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Dashboard") {
		t.Fatalf("dashboard: %d", page.Code)
	}
	csp := page.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "script-src") {
		t.Fatalf("CSP = %q", csp)
	}
	if page.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("admin pages must not be cached")
	}
}

func TestCSRFAndOrigin(t *testing.T) {
	hs := newHarness(t)
	csrf := hs.login()

	// Missing token.
	if rec := hs.do(http.MethodPost, "/links/first/disable", url.Values{}); rec.Code != http.StatusForbidden {
		t.Fatalf("POST without CSRF token: %d", rec.Code)
	}
	if rec := hs.do(http.MethodPost, "/links/first/disable", url.Values{"csrf": {"forged"}}); rec.Code != http.StatusForbidden {
		t.Fatalf("POST with a wrong CSRF token: %d", rec.Code)
	}

	// Cross-origin post, even with the right token.
	req := httptest.NewRequest(http.MethodPost, "http://admin.local/links/first/disable", strings.NewReader(url.Values{"csrf": {csrf}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example")
	for _, c := range hs.cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	hs.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST: %d", rec.Code)
	}

	if l, _ := hs.links.Get(context.Background(), "first"); l.Disabled() {
		t.Fatal("a rejected request changed the link")
	}
}

func TestModerationAndAudit(t *testing.T) {
	hs := newHarness(t)
	csrf := hs.login()
	ctx := context.Background()

	rec := hs.do(http.MethodPost, "/links/first/disable", url.Values{"csrf": {csrf}, "reason": {"phishing report #42"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body)
	}
	if l, _ := hs.links.Get(ctx, "first"); !l.Disabled() {
		t.Fatal("link not disabled")
	}
	if body := hs.do(http.MethodGet, "/links/first", nil).Body.String(); !strings.Contains(body, "disabled") {
		t.Fatal("link page does not show the disabled state")
	}

	// Deleting needs the code typed back.
	hs.do(http.MethodPost, "/links/first/delete", url.Values{"csrf": {csrf}, "confirm": {"wrong"}})
	if _, err := hs.links.Get(ctx, "first"); err != nil {
		t.Fatal("link deleted without confirmation")
	}
	hs.do(http.MethodPost, "/links/first/delete", url.Values{"csrf": {csrf}, "confirm": {"first"}})
	if _, err := hs.links.Get(ctx, "first"); err == nil {
		t.Fatal("link not deleted")
	}

	rec = hs.do(http.MethodPost, "/keys", url.Values{"csrf": {csrf}, "name": {"marketing site"}})
	token := regexp.MustCompile(`usk_[A-Za-z0-9]{40}`).FindString(rec.Body.String())
	if rec.Code != http.StatusOK || token == "" {
		t.Fatalf("create key: %d, token shown: %v", rec.Code, token != "")
	}
	key, err := hs.keys.Authenticate(ctx, token)
	if err != nil {
		t.Fatalf("issued key does not work: %v", err)
	}
	hs.do(http.MethodPost, "/keys/"+key.ID+"/revoke", url.Values{"csrf": {csrf}})
	if _, err := hs.keys.Authenticate(ctx, token); err == nil {
		t.Fatal("revoked key still works")
	}
	if strings.Contains(hs.do(http.MethodGet, "/keys", nil).Body.String(), token) {
		t.Fatal("the key list must never show a token again")
	}

	entries, _ := hs.admin.AuditLog(ctx, 0, 50)
	var actions []string
	for _, e := range entries {
		actions = append(actions, e.Action)
		if e.Actor != "shahid" || e.IP != "192.0.2.10" {
			t.Errorf("entry %+v has wrong actor or IP", e)
		}
	}
	want := "key.revoke key.create link.delete link.disable login"
	if got := strings.Join(actions, " "); got != want {
		t.Fatalf("audit actions = %q, want %q", got, want)
	}
	if entries[3].Detail != "phishing report #42" {
		t.Errorf("disable reason not recorded: %+v", entries[3])
	}

	audit := hs.do(http.MethodGet, "/audit", nil).Body.String()
	if !strings.Contains(audit, "link.disable") || !strings.Contains(audit, "phishing report #42") {
		t.Fatal("audit page does not list the actions")
	}
}

func TestLogout(t *testing.T) {
	hs := newHarness(t)
	csrf := hs.login()
	if rec := hs.do(http.MethodPost, "/logout", url.Values{"csrf": {csrf}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("logout: %d", rec.Code)
	}
	if rec := hs.do(http.MethodGet, "/", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("dashboard after logout: %d", rec.Code)
	}
}

func TestLoginThrottling(t *testing.T) {
	limiter, err := ratelimit.NewMemory(3, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(limiter.Close)
	hs := newHarness(t, func(o *Options) { o.LoginLimiter = limiter })

	for range 3 {
		hs.do(http.MethodPost, "/login", url.Values{"username": {"shahid"}, "password": {"guess guess guess"}})
	}
	rec := hs.do(http.MethodPost, "/login", url.Values{"username": {"shahid"}, "password": {"a very long password"}})
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("4th attempt: %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
}

func TestPagesRender(t *testing.T) {
	hs := newHarness(t)
	hs.login()
	for path, want := range map[string]string{
		"/":             "Top links this week",
		"/links":        "golang.org",
		"/links?q=gola": "second",
		"/links/second": "Moderation",
		"/links/first":  "Total clicks",
		"/keys":         "New key",
		"/audit":        "login",
		"/nope":         "Not found",
		"/links/nope":   "Not found",
	} {
		rec := hs.do(http.MethodGet, path, nil)
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("GET %s: status %d, body does not contain %q", path, rec.Code, want)
		}
	}
	if rec := hs.do(http.MethodGet, "/static/admin.css", nil); rec.Code != http.StatusOK {
		t.Fatalf("stylesheet: %d", rec.Code)
	}

	body := hs.do(http.MethodGet, "/links/second", nil).Body.String()
	if !strings.Contains(body, "Visitors today</span><strong>2</strong>") || !strings.Contains(body, "3 clicks") {
		t.Errorf("link page does not show today's visitors:\n%s", body)
	}
}

func TestBarChart(t *testing.T) {
	days := analytics.FillDays([]analytics.DailyCount{{Date: time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC), Clicks: 5}},
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), 7)
	svg := string(barChart(days))
	if strings.Count(svg, "<rect") != 7 || !strings.Contains(svg, "3 Jan: 5 clicks") || strings.Contains(svg, "style=") ||
		!strings.Contains(svg, "<span>1 Jan</span><span>4 Jan</span><span>7 Jan</span>") {
		t.Fatalf("unexpected chart: %s", svg)
	}
	if formatNumber(1234567) != "1,234,567" || formatNumber(-1000) != "-1,000" || formatNumber(12) != "12" {
		t.Fatal("formatNumber")
	}
	if safeNext("https://evil.example") != "/" || safeNext("/\\evil") != "/" || safeNext("/links?q=x") != "/links?q=x" {
		t.Fatal("safeNext")
	}
}

func TestVariantRows(t *testing.T) {
	link := shortener.Link{Variants: []shortener.Variant{
		{Name: "a", URL: "https://a.example", Weight: 1},
		{Name: "b", URL: "https://b.example", Weight: 2},
	}}
	rows := variantRows(link, []analytics.VariantCount{{Variant: "a", Clicks: 30}, {Variant: "b", Clicks: 10}, {Variant: "gone", Clicks: 99}})
	if len(rows) != 2 || rows[0].Share != 33 || rows[1].Share != 67 || rows[0].Clicks != 30 || rows[0].ClickShare != 75 || rows[1].ClickShare != 25 {
		t.Fatalf("rows = %+v", rows)
	}
	if rows := variantRows(link, nil); rows[0].ClickShare != 0 {
		t.Fatalf("no clicks: %+v", rows)
	}
}
