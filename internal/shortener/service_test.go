package shortener_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aminshahid573/url-shortener/internal/shortener"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
)

type fixedCodes struct {
	codes []string
	i     int
}

func (f *fixedCodes) Generate() (string, error) {
	c := f.codes[f.i%len(f.codes)]
	f.i++
	return c, nil
}

var now = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func newService(opts ...shortener.Option) *shortener.Service {
	opts = append([]shortener.Option{shortener.WithClock(func() time.Time { return now })}, opts...)
	return shortener.NewService(memory.NewLinkStore(), opts...)
}

func TestCreateGeneratesCode(t *testing.T) {
	svc := newService()
	link, err := svc.Create(context.Background(), shortener.CreateParams{URL: "https://example.com"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(link.Code) != 7 {
		t.Errorf("code %q has length %d", link.Code, len(link.Code))
	}
	if !link.CreatedAt.Equal(now) {
		t.Errorf("CreatedAt = %v, want %v", link.CreatedAt, now)
	}
	if !link.ExpiresAt.IsZero() {
		t.Errorf("ExpiresAt = %v, want zero", link.ExpiresAt)
	}

	got, err := svc.Get(context.Background(), link.Code)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.URL != "https://example.com" {
		t.Errorf("URL = %q", got.URL)
	}
}

func TestCreateRetriesOnCollision(t *testing.T) {
	gen := &fixedCodes{codes: []string{"aaaaaaa", "aaaaaaa", "bbbbbbb"}}
	svc := newService(shortener.WithCodeGenerator(gen))
	ctx := context.Background()

	first, err := svc.Create(ctx, shortener.CreateParams{URL: "https://example.com/1"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Create(ctx, shortener.CreateParams{URL: "https://example.com/2"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Code != "aaaaaaa" || second.Code != "bbbbbbb" {
		t.Errorf("codes = %q, %q", first.Code, second.Code)
	}
}

func TestCreateGivesUpAfterMaxAttempts(t *testing.T) {
	gen := &fixedCodes{codes: []string{"aaaaaaa"}}
	svc := newService(shortener.WithCodeGenerator(gen))
	ctx := context.Background()

	if _, err := svc.Create(ctx, shortener.CreateParams{URL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Create(ctx, shortener.CreateParams{URL: "https://example.com"})
	if !errors.Is(err, shortener.ErrCodeTaken) {
		t.Fatalf("err = %v, want ErrCodeTaken", err)
	}
}

func TestCreateWithAlias(t *testing.T) {
	svc := newService()
	ctx := context.Background()

	link, err := svc.Create(ctx, shortener.CreateParams{URL: "https://example.com", Alias: "my-link"})
	if err != nil {
		t.Fatal(err)
	}
	if link.Code != "my-link" {
		t.Errorf("Code = %q, want my-link", link.Code)
	}

	_, err = svc.Create(ctx, shortener.CreateParams{URL: "https://other.com", Alias: "my-link"})
	if !errors.Is(err, shortener.ErrCodeTaken) {
		t.Fatalf("err = %v, want ErrCodeTaken", err)
	}
}

func TestCreateValidation(t *testing.T) {
	svc := newService(shortener.WithBlockedHosts("sho.rt"))
	ctx := context.Background()

	tests := []struct {
		name  string
		p     shortener.CreateParams
		field string
	}{
		{"bad url", shortener.CreateParams{URL: "not a url"}, "url"},
		{"self link", shortener.CreateParams{URL: "https://sho.rt/x"}, "url"},
		{"bad alias", shortener.CreateParams{URL: "https://example.com", Alias: "a b"}, "alias"},
		{"expiry in past", shortener.CreateParams{URL: "https://example.com", ExpiresAt: now.Add(-time.Minute)}, "expires_at"},
		{"expiry now", shortener.CreateParams{URL: "https://example.com", ExpiresAt: now}, "expires_at"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := svc.Create(ctx, tt.p)
			var ve *shortener.ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("err = %v, want ValidationError", err)
			}
			if ve.Field != tt.field {
				t.Errorf("Field = %q, want %q", ve.Field, tt.field)
			}
		})
	}
}

func TestResolve(t *testing.T) {
	current := now
	svc := shortener.NewService(memory.NewLinkStore(), shortener.WithClock(func() time.Time { return current }))
	ctx := context.Background()

	link, err := svc.Create(ctx, shortener.CreateParams{URL: "https://example.com", ExpiresAt: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Resolve(ctx, link.Code); err != nil {
		t.Fatalf("Resolve before expiry: %v", err)
	}

	current = now.Add(time.Hour)
	if _, err := svc.Resolve(ctx, link.Code); !errors.Is(err, shortener.ErrExpired) {
		t.Fatalf("Resolve after expiry: err = %v, want ErrExpired", err)
	}

	if _, err := svc.Get(ctx, link.Code); err != nil {
		t.Fatalf("Get should still return expired links: %v", err)
	}
}

func TestLookupRejectsInvalidCodes(t *testing.T) {
	svc := newService()
	ctx := context.Background()

	for _, code := range []string{"", "../etc", "with space", "x/y"} {
		if _, err := svc.Resolve(ctx, code); !errors.Is(err, shortener.ErrNotFound) {
			t.Errorf("Resolve(%q) err = %v, want ErrNotFound", code, err)
		}
		if err := svc.Delete(ctx, "", code); !errors.Is(err, shortener.ErrNotFound) {
			t.Errorf("Delete(%q) err = %v, want ErrNotFound", code, err)
		}
	}
}

func TestDelete(t *testing.T) {
	svc := newService()
	ctx := context.Background()

	link, err := svc.Create(ctx, shortener.CreateParams{URL: "https://example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, "someone-else", link.Code); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("Delete by another owner: err = %v, want ErrNotFound", err)
	}
	if err := svc.Delete(ctx, "", link.Code); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := svc.Get(ctx, link.Code); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("Get after delete: err = %v, want ErrNotFound", err)
	}
	if err := svc.Delete(ctx, "", link.Code); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("second Delete: err = %v, want ErrNotFound", err)
	}
}

func TestOwnership(t *testing.T) {
	svc := newService()
	ctx := context.Background()

	link, err := svc.Create(ctx, shortener.CreateParams{URL: "https://example.com", OwnerID: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	if link.OwnerID != "alice" {
		t.Fatalf("OwnerID = %q", link.OwnerID)
	}

	if _, err := svc.GetOwned(ctx, "alice", link.Code); err != nil {
		t.Fatalf("owner GetOwned: %v", err)
	}
	for _, other := range []string{"bob", ""} {
		if _, err := svc.GetOwned(ctx, other, link.Code); !errors.Is(err, shortener.ErrNotFound) {
			t.Errorf("GetOwned by %q err = %v, want ErrNotFound", other, err)
		}
	}

	// Redirects are public regardless of owner.
	if _, err := svc.Resolve(ctx, link.Code); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
}

func TestDisable(t *testing.T) {
	svc := newService()
	ctx := context.Background()

	link, err := svc.Create(ctx, shortener.CreateParams{URL: "https://example.com", OwnerID: "alice"})
	if err != nil {
		t.Fatal(err)
	}

	got, err := svc.Disable(ctx, link.Code, true)
	if err != nil || !got.Disabled() {
		t.Fatalf("Disable = %+v, %v", got, err)
	}
	if _, err := svc.Resolve(ctx, link.Code); !errors.Is(err, shortener.ErrDisabled) {
		t.Fatalf("Resolve disabled link: err = %v, want ErrDisabled", err)
	}
	// The owner can still see it, so they know why it stopped working.
	if owned, err := svc.GetOwned(ctx, "alice", link.Code); err != nil || !owned.Disabled() {
		t.Fatalf("GetOwned = %+v, %v", owned, err)
	}

	if _, err := svc.Disable(ctx, link.Code, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Resolve(ctx, link.Code); err != nil {
		t.Fatalf("Resolve after re-enabling: %v", err)
	}

	if _, err := svc.Disable(ctx, "missing", true); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("Disable unknown: err = %v", err)
	}
}

func TestForceDelete(t *testing.T) {
	svc := newService()
	ctx := context.Background()

	link, err := svc.Create(ctx, shortener.CreateParams{URL: "https://example.com", OwnerID: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.ForceDelete(ctx, link.Code); err != nil {
		t.Fatalf("ForceDelete of another owner's link: %v", err)
	}
	if err := svc.ForceDelete(ctx, link.Code); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("second ForceDelete: err = %v", err)
	}
}
