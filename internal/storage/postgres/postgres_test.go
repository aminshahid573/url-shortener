package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aminshahid573/url-shortener/internal/admin"
	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/auth"
	"github.com/aminshahid573/url-shortener/internal/shortener"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

// testPool connects to TEST_DATABASE_URL using a throwaway, fully migrated
// schema, so tests can run in parallel and leave nothing behind.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := emptySchema(t)
	if err := Migrate(context.Background(), pool, discard); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return pool
}

// emptySchema connects to a throwaway schema with no tables.
func emptySchema(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()

	var b [6]byte
	_, _ = rand.Read(b[:])
	schema := "test_" + hex.EncodeToString(b[:])

	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}

	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	return pool
}

func TestMigrateIsIdempotentAndConcurrent(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- Migrate(ctx, pool, discard)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("Migrate: %v", err)
		}
	}

	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM schema_migrations").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if want := len(mustLoadMigrations(t)); n != want {
		t.Fatalf("schema_migrations rows = %d, want %d", n, want)
	}
}

func TestLoadMigrationsValidatesNames(t *testing.T) {
	good := fstest.MapFS{
		"migrations/0002_b.sql": {Data: []byte("SELECT 2")},
		"migrations/0001_a.sql": {Data: []byte("SELECT 1")},
		"migrations/README.md":  {Data: []byte("ignored")},
	}
	ms, err := loadMigrations(good)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || ms[0].version != 1 || ms[1].version != 2 {
		t.Fatalf("migrations = %+v", ms)
	}

	bad := []fstest.MapFS{
		{"migrations/init.sql": {Data: []byte("")}},
		{"migrations/0001_a.sql": {Data: []byte("")}, "migrations/0001_b.sql": {Data: []byte("")}},
	}
	for i, fsys := range bad {
		if _, err := loadMigrations(fsys); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
}

func TestLinkStore(t *testing.T) {
	store := NewLinkStore(testPool(t))
	ctx := context.Background()
	created := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)

	link := shortener.Link{Code: "AbC1234", URL: "https://example.com", CreatedAt: created}
	if err := store.Create(ctx, link); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.Create(ctx, link); !errors.Is(err, shortener.ErrCodeTaken) {
		t.Fatalf("duplicate Create err = %v, want ErrCodeTaken", err)
	}

	// Codes are case sensitive.
	if _, err := store.Get(ctx, "abc1234"); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("Get with different case err = %v, want ErrNotFound", err)
	}

	got, err := store.Get(ctx, "AbC1234")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.URL != link.URL || !got.CreatedAt.Equal(created) || !got.ExpiresAt.IsZero() {
		t.Fatalf("Get = %+v", got)
	}

	exp := created.Add(24 * time.Hour)
	if err := store.Create(ctx, shortener.Link{Code: "expiring", URL: "https://example.com", CreatedAt: created, ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	got, err = store.Get(ctx, "expiring")
	if err != nil || !got.ExpiresAt.Equal(exp) {
		t.Fatalf("Get expiring = %+v, %v", got, err)
	}

	if err := store.Delete(ctx, "AbC1234", ""); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := store.Delete(ctx, "AbC1234", ""); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("second Delete err = %v, want ErrNotFound", err)
	}
}

func TestClickStore(t *testing.T) {
	pool := testPool(t)
	links := NewLinkStore(pool)
	clicks := NewClickStore(pool)
	ctx := context.Background()

	day := time.Date(2026, 6, 10, 0, 0, 0, 0, time.UTC)
	if err := links.Create(ctx, shortener.Link{Code: "stats", URL: "https://example.com", CreatedAt: day}); err != nil {
		t.Fatal(err)
	}

	batch := []analytics.Click{
		{Code: "stats", At: day.Add(-48 * time.Hour), Referrer: "old.com", Device: "desktop"},
		{Code: "stats", At: day.Add(1 * time.Hour), Referrer: "x.com", Device: "mobile"},
		{Code: "stats", At: day.Add(2 * time.Hour), Referrer: "x.com", Device: "mobile"},
		{Code: "stats", At: day.Add(25 * time.Hour), Referrer: ""},
		{Code: "deleted-link", At: day},
	}
	if err := clicks.SaveClicks(ctx, batch); err != nil {
		t.Fatalf("SaveClicks: %v", err)
	}

	s, err := clicks.Stats(ctx, "stats", day)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if s.Total != 4 {
		t.Errorf("Total = %d, want 4 (click for unknown link must be skipped)", s.Total)
	}
	if !s.LastClickAt.Equal(day.Add(25 * time.Hour)) {
		t.Errorf("LastClickAt = %v", s.LastClickAt)
	}
	if len(s.Daily) != 2 || !s.Daily[0].Date.Equal(day) || s.Daily[0].Clicks != 2 || s.Daily[1].Clicks != 1 {
		t.Errorf("Daily = %+v", s.Daily)
	}
	if len(s.TopReferrers) != 3 || s.TopReferrers[0] != (analytics.ReferrerCount{Referrer: "x.com", Clicks: 2}) {
		t.Errorf("TopReferrers = %+v", s.TopReferrers)
	}
	wantDevices := []analytics.DeviceCount{{Device: "mobile", Clicks: 2}, {Device: "desktop", Clicks: 1}, {Device: "other", Clicks: 1}}
	if fmt.Sprint(s.Devices) != fmt.Sprint(wantDevices) {
		t.Errorf("Devices = %+v, want %+v", s.Devices, wantDevices)
	}

	if err := links.Delete(ctx, "stats", ""); err != nil {
		t.Fatal(err)
	}
	s, err = clicks.Stats(ctx, "stats", day)
	if err != nil || s.Total != 0 || !s.LastClickAt.IsZero() {
		t.Fatalf("stats after delete = %+v, %v", s, err)
	}
}

func TestKeyStoreAndOwnership(t *testing.T) {
	pool := testPool(t)
	keys := auth.NewService(NewKeyStore(pool))
	links := NewLinkStore(pool)
	ctx := context.Background()

	token, key, err := keys.Issue(ctx, "integration")
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if got, err := keys.Authenticate(ctx, token); err != nil || got.ID != key.ID {
		t.Fatalf("Authenticate = %+v, %v", got, err)
	}

	if err := links.Create(ctx, shortener.Link{Code: "owned", URL: "https://example.com", CreatedAt: time.Now(), OwnerID: key.ID}); err != nil {
		t.Fatal(err)
	}
	got, err := links.Get(ctx, "owned")
	if err != nil || got.OwnerID != key.ID {
		t.Fatalf("Get = %+v, %v", got, err)
	}

	if err := links.Delete(ctx, "owned", ""); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("anonymous delete err = %v, want ErrNotFound", err)
	}
	if err := links.Delete(ctx, "owned", "otherkey"); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("other owner delete err = %v, want ErrNotFound", err)
	}

	list, err := keys.List(ctx)
	if err != nil || len(list) != 1 || list[0].Revoked() {
		t.Fatalf("List = %+v, %v", list, err)
	}

	if err := keys.Revoke(ctx, key.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := keys.Authenticate(ctx, token); !errors.Is(err, auth.ErrInvalidKey) {
		t.Fatalf("revoked key err = %v", err)
	}
	if err := keys.Revoke(ctx, "missing1"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("revoke unknown err = %v", err)
	}

	// Links survive revocation, and the owner can still delete them.
	if err := links.Delete(ctx, "owned", key.ID); err != nil {
		t.Fatalf("owner delete: %v", err)
	}
}

func TestListAndUpdate(t *testing.T) {
	pool := testPool(t)
	keys := auth.NewService(NewKeyStore(pool))
	links := NewLinkStore(pool)
	ctx := context.Background()

	_, key, err := keys.Issue(ctx, "lister")
	if err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 7 {
		owner := key.ID
		if i == 6 {
			owner = ""
		}
		l := shortener.Link{Code: fmt.Sprintf("code%d", i), URL: "https://example.com", CreatedAt: base.Add(time.Duration(i/2) * time.Minute), OwnerID: owner}
		if err := links.Create(ctx, l); err != nil {
			t.Fatal(err)
		}
	}

	first, err := links.List(ctx, key.ID, shortener.Position{}, 4)
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, l := range first {
		codes = append(codes, l.Code)
	}
	if fmt.Sprint(codes) != "[code5 code4 code3 code2]" {
		t.Fatalf("first page = %v", codes)
	}

	last := first[len(first)-1]
	rest, err := links.List(ctx, key.ID, shortener.Position{CreatedAt: last.CreatedAt, Code: last.Code}, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(rest) != 2 || rest[0].Code != "code1" || rest[1].Code != "code0" {
		t.Fatalf("second page = %+v", rest)
	}

	anon, err := links.List(ctx, "", shortener.Position{}, 10)
	if err != nil || len(anon) != 1 || anon[0].Code != "code6" {
		t.Fatalf("anonymous list = %+v, %v", anon, err)
	}

	newURL := "https://example.org"
	exp := base.Add(time.Hour)
	got, err := links.Update(ctx, "code0", key.ID, shortener.Update{URL: &newURL, ExpiresAt: &exp})
	if err != nil || got.URL != newURL || !got.ExpiresAt.Equal(exp) {
		t.Fatalf("Update = %+v, %v", got, err)
	}
	got, err = links.Update(ctx, "code0", key.ID, shortener.Update{ClearExpiry: true})
	if err != nil || got.URL != newURL || !got.ExpiresAt.IsZero() {
		t.Fatalf("clear expiry = %+v, %v", got, err)
	}
	if _, err := links.Update(ctx, "code0", "", shortener.Update{URL: &newURL}); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("anonymous update of owned link: err = %v", err)
	}
}

func mustLoadMigrations(t *testing.T) []migration {
	t.Helper()
	ms, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

func TestRollupsUnderConcurrentWriters(t *testing.T) {
	pool := testPool(t)
	links := NewLinkStore(pool)
	clicks := NewClickStore(pool)
	ctx := context.Background()

	day := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	for _, code := range []string{"aa", "bb", "cc"} {
		if err := links.Create(ctx, shortener.Link{Code: code, URL: "https://example.com", CreatedAt: day}); err != nil {
			t.Fatal(err)
		}
	}

	// Writers insert overlapping keys in opposite orders, which deadlocks
	// unless the upserts lock rows in a consistent order.
	const writers, batches = 6, 10
	var wg sync.WaitGroup
	errs := make(chan error, writers*batches)
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			order := []string{"aa", "bb", "cc"}
			if w%2 == 1 {
				order = []string{"cc", "bb", "aa"}
			}
			for range batches {
				var batch []analytics.Click
				for _, code := range order {
					batch = append(batch,
						analytics.Click{Code: code, At: day, Referrer: "r.com", Device: "mobile"},
						analytics.Click{Code: code, At: day.Add(24 * time.Hour), Referrer: "s.com", Device: "desktop"},
					)
				}
				errs <- clicks.SaveClicks(ctx, batch)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("SaveClicks: %v", err)
		}
	}

	want := int64(writers * batches * 2)
	for _, code := range []string{"aa", "bb", "cc"} {
		s, err := clicks.Stats(ctx, code, day.AddDate(0, 0, -1))
		if err != nil {
			t.Fatal(err)
		}
		var daily int64
		for _, d := range s.Daily {
			daily += d.Clicks
		}
		var raw int64
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM clicks WHERE code = $1", code).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if s.Total != want || daily != want || raw != want {
			t.Errorf("%s: total=%d daily=%d raw=%d, want %d", code, s.Total, daily, raw, want)
		}
	}
}

func TestSaveClicksDeduplicatesByEventID(t *testing.T) {
	pool := testPool(t)
	links := NewLinkStore(pool)
	clicks := NewClickStore(pool)
	ctx := context.Background()

	if err := links.Create(ctx, shortener.Link{Code: "once", URL: "https://example.com", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	batch := []analytics.Click{
		{ID: "evt-1", Code: "once", At: at},
		{ID: "evt-2", Code: "once", At: at},
		{Code: "once", At: at},
	}
	for range 3 {
		if err := clicks.SaveClicks(ctx, batch); err != nil {
			t.Fatal(err)
		}
	}

	s, err := clicks.Stats(ctx, "once", at.AddDate(0, 0, -1))
	if err != nil {
		t.Fatal(err)
	}
	// Two clicks with IDs are stored once; the one without an ID each time.
	if s.Total != 5 {
		t.Fatalf("Total = %d, want 5", s.Total)
	}
}

func TestSetDisabledAndForceDelete(t *testing.T) {
	pool := testPool(t)
	keys := auth.NewService(NewKeyStore(pool))
	links := NewLinkStore(pool)
	ctx := context.Background()

	_, key, err := keys.Issue(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if err := links.Create(ctx, shortener.Link{Code: "bad", URL: "https://example.com", CreatedAt: time.Now(), OwnerID: key.ID}); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	got, err := links.SetDisabled(ctx, "bad", at)
	if err != nil || !got.DisabledAt.Equal(at) {
		t.Fatalf("SetDisabled = %+v, %v", got, err)
	}
	if got, _ := links.Get(ctx, "bad"); !got.DisabledAt.Equal(at) {
		t.Fatalf("Get after disable = %+v", got)
	}
	if got, err := links.SetDisabled(ctx, "bad", time.Time{}); err != nil || got.Disabled() {
		t.Fatalf("re-enable = %+v, %v", got, err)
	}
	if _, err := links.SetDisabled(ctx, "nope", at); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("SetDisabled unknown: %v", err)
	}

	if err := links.ForceDelete(ctx, "bad"); err != nil {
		t.Fatal(err)
	}
	if err := links.ForceDelete(ctx, "bad"); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("second ForceDelete: %v", err)
	}
}

func TestAdminStore(t *testing.T) {
	store := NewAdminStore(testPool(t))
	ctx := context.Background()

	u, err := store.CreateUser(ctx, admin.User{Username: "root", PasswordHash: "h", CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateUser(ctx, admin.User{Username: "root", PasswordHash: "h", CreatedAt: time.Now()}); !errors.Is(err, admin.ErrUserExists) {
		t.Fatalf("duplicate: %v", err)
	}

	exp := time.Now().Add(time.Hour).UTC().Truncate(time.Microsecond)
	sess := admin.Session{IDHash: "abc", UserID: u.ID, CSRFToken: "csrf", CreatedAt: time.Now(), ExpiresAt: exp}
	if err := store.CreateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	expired := admin.Session{IDHash: "old", UserID: u.ID, CSRFToken: "c", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(-time.Minute)}
	if err := store.CreateSession(ctx, expired); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetSession(ctx, "abc")
	if err != nil || got.Username != "root" || !got.ExpiresAt.Equal(exp) {
		t.Fatalf("GetSession = %+v, %v", got, err)
	}
	if n, err := store.DeleteExpiredSessions(ctx, time.Now()); err != nil || n != 1 {
		t.Fatalf("DeleteExpiredSessions = %d, %v", n, err)
	}

	if err := store.AddAudit(ctx, admin.AuditEntry{At: time.Now(), Actor: "root", Action: "key.create", Target: "k1"}); err != nil {
		t.Fatal(err)
	}
	entries, err := store.ListAudit(ctx, 0, 10)
	if err != nil || len(entries) != 1 || entries[0].Actor != "root" {
		t.Fatalf("ListAudit = %+v, %v", entries, err)
	}

	// Deleting a user ends their sessions but keeps the audit trail.
	if err := store.DeleteUser(ctx, "root"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetSession(ctx, "abc"); !errors.Is(err, admin.ErrNotFound) {
		t.Fatalf("session after user deletion: %v", err)
	}
	if entries, _ := store.ListAudit(ctx, 0, 10); len(entries) != 1 {
		t.Fatal("audit log lost entries when the user was deleted")
	}
}

func TestInsights(t *testing.T) {
	pool := testPool(t)
	links := NewLinkStore(pool)
	clicks := NewClickStore(pool)
	insights := NewInsights(pool)
	ctx := context.Background()

	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	for i, l := range []struct{ code, url string }{
		{"alpha", "https://example.com/a"},
		{"beta", "https://golang.org/doc"},
		{"pct_1", "https://example.com/100%"},
	} {
		if err := links.Create(ctx, shortener.Link{Code: l.code, URL: l.url, CreatedAt: now.Add(time.Duration(i) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := links.SetDisabled(ctx, "beta", now); err != nil {
		t.Fatal(err)
	}
	batch := []analytics.Click{
		{Code: "alpha", At: now}, {Code: "alpha", At: now}, {Code: "beta", At: now.AddDate(0, 0, -1)},
		{Code: "alpha", At: now.AddDate(0, 0, -30)},
	}
	if err := clicks.SaveClicks(ctx, batch); err != nil {
		t.Fatal(err)
	}

	o, err := insights.Overview(ctx, now, 7)
	if err != nil {
		t.Fatal(err)
	}
	if o.Links != 3 || o.DisabledLinks != 1 || o.ClicksToday != 2 || o.ClicksInRange != 3 || len(o.Daily) != 7 {
		t.Fatalf("Overview = %+v", o)
	}
	if len(o.TopLinks) != 2 || o.TopLinks[0].Code != "alpha" || o.TopLinks[0].Clicks != 2 {
		t.Fatalf("TopLinks = %+v", o.TopLinks)
	}

	search := func(q string) []string {
		res, err := insights.SearchLinks(ctx, q, shortener.Position{}, 10)
		if err != nil {
			t.Fatal(err)
		}
		var codes []string
		for _, l := range res {
			codes = append(codes, l.Code)
		}
		return codes
	}
	for q, want := range map[string]string{
		"":         "[pct_1 beta alpha]",
		"al":       "[alpha]",
		"golang":   "[beta]",
		"%":        "[pct_1]",
		"pct_":     "[pct_1]",
		"nothing!": "[]",
	} {
		if got := fmt.Sprint(search(q)); got != want {
			t.Errorf("search %q = %s, want %s", q, got, want)
		}
	}
}

func TestSplitLinks(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	links := NewLinkStore(pool)
	svc := shortener.NewService(links)

	link, err := svc.Create(ctx, shortener.CreateParams{Alias: "split", Variants: []shortener.Variant{
		{URL: "https://a.example", Weight: 3},
		{Name: "new-page", URL: "https://b.example"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := links.Get(ctx, "split")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Variants) != 2 || got.Variants[0] != link.Variants[0] || got.Variants[1] != link.Variants[1] || got.URL != "https://a.example" {
		t.Fatalf("Get = %+v", got)
	}

	plain, err := svc.Create(ctx, shortener.CreateParams{URL: "https://plain.example"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := links.Get(ctx, plain.Code); got.Variants != nil {
		t.Errorf("plain link has variants %+v", got.Variants)
	}

	clicks := NewClickStore(pool)
	now := time.Now().UTC()
	if err := clicks.SaveClicks(ctx, []analytics.Click{
		{ID: "1", Code: "split", At: now, Variant: "a"},
		{ID: "2", Code: "split", At: now, Variant: "a"},
		{ID: "3", Code: "split", At: now, Variant: "new-page"},
		{ID: "4", Code: plain.Code, At: now},
	}); err != nil {
		t.Fatal(err)
	}
	st, err := clicks.Stats(ctx, "split", now.AddDate(0, 0, -1))
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Variants) != 2 || st.Variants[0] != (analytics.VariantCount{Variant: "a", Clicks: 2}) || st.Variants[1] != (analytics.VariantCount{Variant: "new-page", Clicks: 1}) {
		t.Fatalf("variant counts = %+v", st.Variants)
	}
	if st, _ := clicks.Stats(ctx, plain.Code, now); len(st.Variants) != 0 {
		t.Errorf("plain link has variant counts %+v", st.Variants)
	}

	// Updates: new variants set the URL, a URL clears the variants, and an
	// empty list clears them while keeping the URL.
	vs := []shortener.Variant{{URL: "https://c.example"}, {URL: "https://d.example"}}
	got, err = svc.Update(ctx, "", plain.Code, shortener.Update{Variants: &vs})
	if err != nil || got.URL != "https://c.example" || len(got.Variants) != 2 {
		t.Fatalf("set variants: %+v, %v", got, err)
	}
	none := []shortener.Variant{}
	got, err = svc.Update(ctx, "", plain.Code, shortener.Update{Variants: &none})
	if err != nil || got.URL != "https://c.example" || got.Variants != nil {
		t.Fatalf("clear variants: %+v, %v", got, err)
	}
	url := "https://e.example"
	got, err = svc.Update(ctx, "", "split", shortener.Update{URL: &url})
	if err != nil || got.URL != url || got.Variants != nil {
		t.Fatalf("set url: %+v, %v", got, err)
	}

	// The raw variant survives a move between partitions.
	if err := NewPartitions(pool, 0, discard).Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	var variant string
	if err := pool.QueryRow(ctx, `SELECT variant FROM clicks WHERE event_id = '3'`).Scan(&variant); err != nil || variant != "new-page" {
		t.Errorf("variant after partition move = %q, %v", variant, err)
	}
}
