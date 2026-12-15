package shortener_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aminshahid573/url-shortener/internal/shortener"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
)

func TestListPaginates(t *testing.T) {
	current := now
	svc := shortener.NewService(memory.NewLinkStore(), shortener.WithClock(func() time.Time { return current }))
	ctx := context.Background()

	// Two links share each timestamp so the code tie-breaker is exercised.
	var want []string
	for i := range 25 {
		current = now.Add(time.Duration(i/2) * time.Second)
		alias := fmt.Sprintf("link-%02d", i)
		if _, err := svc.Create(ctx, shortener.CreateParams{URL: "https://example.com", Alias: alias, OwnerID: "alice"}); err != nil {
			t.Fatal(err)
		}
		want = append([]string{alias}, want...)
	}
	if _, err := svc.Create(ctx, shortener.CreateParams{URL: "https://example.com", Alias: "bobs", OwnerID: "bob"}); err != nil {
		t.Fatal(err)
	}

	var (
		got    []string
		cursor string
		pages  int
	)
	for {
		page, err := svc.List(ctx, "alice", cursor, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range page.Links {
			got = append(got, l.Code)
		}
		pages++
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}

	if pages != 3 {
		t.Errorf("pages = %d, want 3", pages)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("order:\n got %v\nwant %v", got, want)
	}
}

func TestListRejectsBadCursor(t *testing.T) {
	svc := newService()
	for _, c := range []string{"!!!", "e30", shortener.EncodeCursor(shortener.Position{Code: "x y"})} {
		if _, err := svc.List(context.Background(), "", c, 10); !errors.Is(err, shortener.ErrInvalidCursor) {
			t.Errorf("cursor %q: err = %v, want ErrInvalidCursor", c, err)
		}
	}
}

func TestCursorRoundTrip(t *testing.T) {
	p := shortener.Position{CreatedAt: time.Date(2026, 3, 4, 5, 6, 7, 123456000, time.UTC), Code: "abc_1"}
	got, err := shortener.DecodeCursor(shortener.EncodeCursor(p))
	if err != nil || !got.CreatedAt.Equal(p.CreatedAt) || got.Code != p.Code {
		t.Fatalf("round trip = %+v, %v", got, err)
	}
}

func TestUpdate(t *testing.T) {
	svc := newService(shortener.WithBlockedHosts("sho.rt"))
	ctx := context.Background()

	link, err := svc.Create(ctx, shortener.CreateParams{URL: "https://example.com", OwnerID: "alice", ExpiresAt: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}

	newURL := "HTTPS://Example.ORG/new"
	got, err := svc.Update(ctx, "alice", link.Code, shortener.Update{URL: &newURL})
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://example.org/new" || !got.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("after URL update: %+v", got)
	}

	got, err = svc.Update(ctx, "alice", link.Code, shortener.Update{ClearExpiry: true})
	if err != nil || !got.ExpiresAt.IsZero() {
		t.Fatalf("after clearing expiry: %+v, %v", got, err)
	}

	exp := now.Add(48 * time.Hour)
	got, err = svc.Update(ctx, "alice", link.Code, shortener.Update{ExpiresAt: &exp})
	if err != nil || !got.ExpiresAt.Equal(exp) {
		t.Fatalf("after setting expiry: %+v, %v", got, err)
	}

	past := now.Add(-time.Minute)
	self := "https://sho.rt/loop"
	bad := []shortener.Update{
		{},
		{URL: &self},
		{ExpiresAt: &past},
		{ExpiresAt: &exp, ClearExpiry: true},
	}
	for i, u := range bad {
		var ve *shortener.ValidationError
		if _, err := svc.Update(ctx, "alice", link.Code, u); !errors.As(err, &ve) {
			t.Errorf("case %d: err = %v, want ValidationError", i, err)
		}
	}

	if _, err := svc.Update(ctx, "bob", link.Code, shortener.Update{URL: &newURL}); !errors.Is(err, shortener.ErrNotFound) {
		t.Fatalf("other owner: err = %v, want ErrNotFound", err)
	}
}
