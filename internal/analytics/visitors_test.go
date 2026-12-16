package analytics

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"
)

type fakeCounter struct {
	added    []Click
	addErr   error
	counts   map[time.Time]int64
	countErr error
	asked    []time.Time
	short    bool
}

func (c *fakeCounter) AddVisitors(_ context.Context, clicks []Click) error {
	if c.addErr != nil {
		return c.addErr
	}
	c.added = append(c.added, clicks...)
	return nil
}

func (c *fakeCounter) CountVisitors(_ context.Context, _ string, days []time.Time) ([]int64, error) {
	if c.countErr != nil {
		return nil, c.countErr
	}
	c.asked = append(c.asked, days...)
	out := make([]int64, len(days))
	for i, d := range days {
		out[i] = c.counts[d]
	}
	if c.short {
		out = out[:len(out)-1]
	}
	return out, nil
}

type recordingStore struct {
	fixedStatsStore
	saved   []Click
	saveErr error
}

func (s *recordingStore) SaveClicks(_ context.Context, clicks []Click) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	s.saved = append(s.saved, clicks...)
	return nil
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestWithVisitorsSavesClicksBeforeCounting(t *testing.T) {
	clicks := []Click{{ID: "1", Code: "abc", Visitor: "v1"}}

	store, counter := &recordingStore{}, &fakeCounter{}
	if err := WithVisitors(store, counter, quiet).SaveClicks(context.Background(), clicks); err != nil {
		t.Fatal(err)
	}
	if len(store.saved) != 1 || len(counter.added) != 1 {
		t.Fatalf("saved %d, counted %d", len(store.saved), len(counter.added))
	}

	// A failed save must not count visitors for clicks that were not stored.
	store, counter = &recordingStore{saveErr: errors.New("db down")}, &fakeCounter{}
	if err := WithVisitors(store, counter, quiet).SaveClicks(context.Background(), clicks); err == nil {
		t.Fatal("expected the store error")
	}
	if len(counter.added) != 0 {
		t.Error("visitors counted although the clicks were not saved")
	}

	// A failed count is reported so a queue retries the batch.
	counterErr := errors.New("redis down")
	store, counter = &recordingStore{}, &fakeCounter{addErr: counterErr}
	err := WithVisitors(store, counter, quiet).SaveClicks(context.Background(), clicks)
	if !errors.Is(err, counterErr) {
		t.Fatalf("err = %v, want the counter error", err)
	}
}

func TestWithVisitorsAddsDailyCounts(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 3, d, 0, 0, 0, 0, time.UTC) }
	daily := []DailyCount{
		{Date: day(8), Clicks: 3},
		{Date: day(9), Clicks: 0},
		{Date: day(10).Add(5 * time.Hour), Clicks: 4},
	}
	store := &recordingStore{fixedStatsStore: fixedStatsStore{stats: Stats{Total: 7, Daily: daily}}}
	counter := &fakeCounter{counts: map[time.Time]int64{day(8): 2, day(9): 9, day(10): 1}}

	st, err := WithVisitors(store, counter, quiet).Stats(context.Background(), "abc", day(1))
	if err != nil {
		t.Fatal(err)
	}
	if !st.HasVisitors {
		t.Error("HasVisitors = false")
	}
	if got := []int64{st.Daily[0].Visitors, st.Daily[1].Visitors, st.Daily[2].Visitors}; !slices.Equal(got, []int64{2, 0, 1}) {
		t.Errorf("visitors = %v, want [2 0 1]", got)
	}
	if !slices.Equal(counter.asked, []time.Time{day(8), day(10)}) {
		t.Errorf("asked for %v, want only days with clicks, truncated to midnight", counter.asked)
	}
	if daily[0].Visitors != 0 {
		t.Error("the store's slice was modified")
	}
}

func TestWithVisitorsDegradesWhenCounterFails(t *testing.T) {
	day := time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)
	stats := Stats{Total: 3, Daily: []DailyCount{{Date: day, Clicks: 3}}}

	for name, counter := range map[string]*fakeCounter{
		"error":       {countErr: errors.New("redis down")},
		"wrong count": {counts: map[time.Time]int64{day: 1}, short: true},
	} {
		t.Run(name, func(t *testing.T) {
			store := &recordingStore{fixedStatsStore: fixedStatsStore{stats: stats}}
			st, err := WithVisitors(store, counter, quiet).Stats(context.Background(), "abc", day)
			if err != nil {
				t.Fatalf("stats failed: %v", err)
			}
			if st.HasVisitors || st.Total != 3 {
				t.Errorf("got %+v, want clicks without visitors", st)
			}
		})
	}
}

func TestWithVisitorsWithoutClicks(t *testing.T) {
	counter := &fakeCounter{}
	st, err := WithVisitors(&recordingStore{}, counter, quiet).Stats(context.Background(), "abc", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !st.HasVisitors || len(counter.asked) != 0 {
		t.Errorf("HasVisitors = %v, asked = %v", st.HasVisitors, counter.asked)
	}
}

func TestFillDaysKeepsVisitors(t *testing.T) {
	since := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	got := FillDays([]DailyCount{{Date: since.AddDate(0, 0, 1), Clicks: 5, Visitors: 3}}, since, 3)
	if got[1].Visitors != 3 || got[0].Visitors != 0 || got[2].Visitors != 0 {
		t.Errorf("FillDays = %+v", got)
	}
}
