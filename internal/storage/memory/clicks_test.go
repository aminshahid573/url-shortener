package memory

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/aminshahid573/url-shortener/internal/analytics"
)

func TestClickStoreStats(t *testing.T) {
	store := NewClickStore()
	ctx := context.Background()
	base := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)

	var clicks []analytics.Click
	for i := range 3 {
		clicks = append(clicks, analytics.Click{Code: "abc", At: base.AddDate(0, 0, -2), Referrer: "old.com"})
		clicks = append(clicks, analytics.Click{Code: "abc", At: base.Add(time.Duration(i) * time.Minute), Referrer: "x.com"})
	}
	clicks = append(clicks, analytics.Click{Code: "abc", At: base, Referrer: ""})
	clicks = append(clicks, analytics.Click{Code: "other", At: base})
	for i := range 15 {
		clicks = append(clicks, analytics.Click{Code: "abc", At: base, Referrer: fmt.Sprintf("site%02d.com", i)})
	}

	if err := store.SaveClicks(ctx, clicks); err != nil {
		t.Fatal(err)
	}

	s, err := store.Stats(ctx, "abc", base.AddDate(0, 0, -1))
	if err != nil {
		t.Fatal(err)
	}
	if s.Total != 22 {
		t.Errorf("Total = %d, want 22", s.Total)
	}
	if !s.LastClickAt.Equal(base.Add(2 * time.Minute)) {
		t.Errorf("LastClickAt = %v", s.LastClickAt)
	}
	if len(s.Daily) != 1 || s.Daily[0].Clicks != 19 {
		t.Errorf("Daily = %+v, want one day with 19 clicks", s.Daily)
	}
	if len(s.TopReferrers) != analytics.TopReferrerLimit {
		t.Fatalf("len(TopReferrers) = %d", len(s.TopReferrers))
	}
	if s.TopReferrers[0].Referrer != "old.com" && s.TopReferrers[0].Referrer != "x.com" {
		t.Errorf("TopReferrers[0] = %+v", s.TopReferrers[0])
	}
	if s.TopReferrers[0].Clicks != 3 {
		t.Errorf("top referrer clicks = %d, want 3", s.TopReferrers[0].Clicks)
	}
}

func TestClickStoreUnknownCode(t *testing.T) {
	s, err := NewClickStore().Stats(context.Background(), "none", time.Time{})
	if err != nil || s.Total != 0 {
		t.Fatalf("Stats = %+v, %v", s, err)
	}
}
