package analytics

import (
	"context"
	"testing"
	"time"
)

type fixedStatsStore struct {
	stats Stats
	since time.Time
}

func (s *fixedStatsStore) SaveClicks(context.Context, []Click) error { return nil }

func (s *fixedStatsStore) Stats(_ context.Context, _ string, since time.Time) (Stats, error) {
	s.since = since
	return s.stats, nil
}

func TestReaderFillsMissingDays(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 3, d, 0, 0, 0, 0, time.UTC) }
	store := &fixedStatsStore{stats: Stats{
		Total: 7,
		Daily: []DailyCount{{Date: day(8), Clicks: 3}, {Date: day(10), Clicks: 4}},
	}}

	r := NewReader(store)
	r.now = func() time.Time { return time.Date(2026, 3, 10, 18, 30, 0, 0, time.UTC) }

	s, err := r.Stats(context.Background(), "abc", 5)
	if err != nil {
		t.Fatal(err)
	}
	if !store.since.Equal(day(6)) {
		t.Errorf("since = %v, want %v", store.since, day(6))
	}

	want := []int64{0, 0, 3, 0, 4}
	if len(s.Daily) != len(want) {
		t.Fatalf("len(Daily) = %d, want %d", len(s.Daily), len(want))
	}
	for i, d := range s.Daily {
		if !d.Date.Equal(day(6+i)) || d.Clicks != want[i] {
			t.Errorf("Daily[%d] = %v %d, want %v %d", i, d.Date, d.Clicks, day(6+i), want[i])
		}
	}
}

func TestReaderClampsDays(t *testing.T) {
	store := &fixedStatsStore{}
	r := NewReader(store)

	s, _ := r.Stats(context.Background(), "abc", 0)
	if len(s.Daily) != 1 {
		t.Errorf("days=0 gave %d days, want 1", len(s.Daily))
	}
	s, _ = r.Stats(context.Background(), "abc", 10_000)
	if len(s.Daily) != MaxDays {
		t.Errorf("days=10000 gave %d days, want %d", len(s.Daily), MaxDays)
	}
}
