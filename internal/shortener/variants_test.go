package shortener_test

import (
	"context"
	"errors"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/aminshahid573/url-shortener/internal/shortener"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
)

func TestPickVariant(t *testing.T) {
	link := shortener.Link{Variants: []shortener.Variant{
		{Name: "a", URL: "https://a.example", Weight: 1},
		{Name: "b", URL: "https://b.example", Weight: 3},
	}}

	want := []string{"a", "b", "b", "b", "a"}
	for roll, name := range want {
		v, ok := link.PickVariant(uint64(roll))
		if !ok || v.Name != name {
			t.Errorf("roll %d picked %q, want %q", roll, v.Name, name)
		}
	}
	if v, _ := link.PickVariant(^uint64(0)); v.Name == "" {
		t.Error("largest roll picked nothing")
	}

	counts := map[string]int{}
	r := rand.New(rand.NewPCG(1, 2))
	const n = 40_000
	for range n {
		v, _ := link.PickVariant(r.Uint64())
		counts[v.Name]++
	}
	if share := float64(counts["b"]) / n; share < 0.73 || share > 0.77 {
		t.Errorf("b got %.3f of traffic, want about 0.75", share)
	}

	if _, ok := (shortener.Link{URL: "https://example.com"}).PickVariant(7); ok {
		t.Error("a link without variants picked one")
	}
}

func TestCreateSplitLink(t *testing.T) {
	svc := newService(shortener.WithBlockedHosts("sho.rt"))
	ctx := context.Background()

	link, err := svc.Create(ctx, shortener.CreateParams{Variants: []shortener.Variant{
		{URL: "https://A.example/x"},
		{URL: "https://b.example", Weight: 3},
		{Name: "control-2", URL: "https://c.example", Weight: 1000},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := []shortener.Variant{
		{Name: "a", URL: "https://a.example/x", Weight: 1},
		{Name: "b", URL: "https://b.example", Weight: 3},
		{Name: "control-2", URL: "https://c.example", Weight: 1000},
	}
	if len(link.Variants) != len(want) {
		t.Fatalf("variants = %+v", link.Variants)
	}
	for i := range want {
		if link.Variants[i] != want[i] {
			t.Errorf("variant %d = %+v, want %+v", i, link.Variants[i], want[i])
		}
	}
	if link.URL != "https://a.example/x" {
		t.Errorf("URL = %q, want the first variant's", link.URL)
	}

	got, err := svc.Get(ctx, link.Code)
	if err != nil || len(got.Variants) != 3 {
		t.Fatalf("Get = %+v, %v", got, err)
	}
}

func TestSplitLinkValidation(t *testing.T) {
	svc := newService(shortener.WithBlockedHosts("sho.rt"))
	two := func(a, b shortener.Variant) []shortener.Variant { return []shortener.Variant{a, b} }
	ok := shortener.Variant{URL: "https://ok.example"}

	many := make([]shortener.Variant, shortener.MaxVariants+1)
	for i := range many {
		many[i] = ok
		many[i].Name = string(rune('a' + i))
	}

	cases := []struct {
		name   string
		params shortener.CreateParams
		field  string
	}{
		{"one variant", shortener.CreateParams{Variants: []shortener.Variant{ok}}, "variants"},
		{"too many", shortener.CreateParams{Variants: many}, "variants"},
		{"url and variants", shortener.CreateParams{URL: "https://x.example", Variants: two(ok, ok)}, "url"},
		{"duplicate default names", shortener.CreateParams{Variants: two(ok, shortener.Variant{Name: "a", URL: "https://b.example"})}, "variants[1].name"},
		{"bad name", shortener.CreateParams{Variants: two(shortener.Variant{Name: "Big", URL: "https://a.example"}, ok)}, "variants[0].name"},
		{"long name", shortener.CreateParams{Variants: two(ok, shortener.Variant{Name: "x23456789012345678901234567890123", URL: "https://a.example"})}, "variants[1].name"},
		{"negative weight", shortener.CreateParams{Variants: two(ok, shortener.Variant{URL: "https://a.example", Weight: -1})}, "variants[1].weight"},
		{"weight too big", shortener.CreateParams{Variants: two(ok, shortener.Variant{URL: "https://a.example", Weight: shortener.MaxWeight + 1})}, "variants[1].weight"},
		{"bad url", shortener.CreateParams{Variants: two(ok, shortener.Variant{URL: "ftp://a.example"})}, "variants[1].url"},
		{"own host", shortener.CreateParams{Variants: two(shortener.Variant{URL: "https://sho.rt/x"}, ok)}, "variants[0].url"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Create(context.Background(), tc.params)
			var ve *shortener.ValidationError
			if !errors.As(err, &ve) || ve.Field != tc.field {
				t.Fatalf("err = %v, want a validation error on %s", err, tc.field)
			}
		})
	}
}

func TestUpdateSplitLink(t *testing.T) {
	svc := newService()
	ctx := context.Background()
	link, err := svc.Create(ctx, shortener.CreateParams{URL: "https://plain.example"})
	if err != nil {
		t.Fatal(err)
	}

	variants := []shortener.Variant{{URL: "https://a.example"}, {URL: "https://b.example", Weight: 2}}
	link, err = svc.Update(ctx, "", link.Code, shortener.Update{Variants: &variants})
	if err != nil {
		t.Fatal(err)
	}
	if len(link.Variants) != 2 || link.URL != "https://a.example" || link.Variants[0].Name != "a" {
		t.Fatalf("after setting variants: %+v", link)
	}

	// Changing only the expiry keeps the variants.
	exp := now.Add(time.Hour)
	if link, err = svc.Update(ctx, "", link.Code, shortener.Update{ExpiresAt: &exp}); err != nil || len(link.Variants) != 2 {
		t.Fatalf("after expiry change: %+v, %v", link, err)
	}

	none := []shortener.Variant{}
	link, err = svc.Update(ctx, "", link.Code, shortener.Update{Variants: &none})
	if err != nil {
		t.Fatal(err)
	}
	if len(link.Variants) != 0 || link.URL != "https://a.example" {
		t.Fatalf("after clearing variants: %+v", link)
	}

	link, _ = svc.Update(ctx, "", link.Code, shortener.Update{Variants: &variants})
	url := "https://single.example"
	link, err = svc.Update(ctx, "", link.Code, shortener.Update{URL: &url})
	if err != nil || len(link.Variants) != 0 || link.URL != url {
		t.Fatalf("a new URL should replace the variants: %+v, %v", link, err)
	}

	if _, err := svc.Update(ctx, "", link.Code, shortener.Update{URL: &url, Variants: &variants}); err == nil {
		t.Error("setting both url and variants was accepted")
	}
	bad := []shortener.Variant{{URL: "https://a.example"}}
	if _, err := svc.Update(ctx, "", link.Code, shortener.Update{Variants: &bad}); err == nil {
		t.Error("a single variant was accepted")
	}
}

func TestMemoryStoreDoesNotShareVariants(t *testing.T) {
	store := memory.NewLinkStore()
	svc := shortener.NewService(store)
	ctx := context.Background()
	link, err := svc.Create(ctx, shortener.CreateParams{Variants: []shortener.Variant{{URL: "https://a.example"}, {URL: "https://b.example"}}})
	if err != nil {
		t.Fatal(err)
	}
	link.Variants[0].URL = "https://changed.example"

	got, _ := svc.Get(ctx, link.Code)
	got.Variants[1].URL = "https://changed.example"
	again, _ := svc.Get(ctx, link.Code)
	if again.Variants[0].URL != "https://a.example" || again.Variants[1].URL != "https://b.example" {
		t.Fatalf("store was modified through a returned link: %+v", again.Variants)
	}
}
