package analytics

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// VisitorCounter counts distinct visitors per link and UTC day.
//
// AddVisitors must be idempotent: adding a visitor that was already counted
// for that link and day changes nothing. CountVisitors returns one count per
// entry in days.
type VisitorCounter interface {
	AddVisitors(ctx context.Context, clicks []Click) error
	CountVisitors(ctx context.Context, code string, days []time.Time) ([]int64, error)
}

// WithVisitors returns a Store that also counts unique visitors.
//
// SaveClicks stores the clicks first and then counts their visitors. If
// counting fails the error is returned so that a queue redelivers the
// batch; clicks are deduplicated by ID and counting is idempotent, so the
// retry neither loses nor double counts anything.
//
// Stats adds visitor counts to the daily series. If the counter cannot be
// reached the stats are returned without them rather than failing.
func WithVisitors(store Store, counter VisitorCounter, logger *slog.Logger) Store {
	return &visitorStore{Store: store, counter: counter, logger: logger}
}

type visitorStore struct {
	Store
	counter VisitorCounter
	logger  *slog.Logger
}

func (s *visitorStore) SaveClicks(ctx context.Context, clicks []Click) error {
	if err := s.Store.SaveClicks(ctx, clicks); err != nil {
		return err
	}
	if err := s.counter.AddVisitors(ctx, clicks); err != nil {
		return fmt.Errorf("count visitors: %w", err)
	}
	return nil
}

func (s *visitorStore) Stats(ctx context.Context, code string, since time.Time) (Stats, error) {
	st, err := s.Store.Stats(ctx, code, since)
	if err != nil {
		return Stats{}, err
	}

	// Only days with clicks can have visitors. Asking for those alone also
	// keeps a code that was deleted and reused from showing the visitors
	// of the old link, whose clicks were deleted with it.
	var (
		days []time.Time
		idx  []int
	)
	for i, d := range st.Daily {
		if d.Clicks > 0 {
			days = append(days, truncateDay(d.Date))
			idx = append(idx, i)
		}
	}
	if len(days) > 0 {
		counts, err := s.counter.CountVisitors(ctx, code, days)
		if err == nil && len(counts) != len(days) {
			err = fmt.Errorf("got %d counts for %d days", len(counts), len(days))
		}
		if err != nil {
			s.logger.WarnContext(ctx, "count visitors", "code", code, "err", err)
			return st, nil
		}
		// Daily is the store's slice, so copy it before writing.
		daily := make([]DailyCount, len(st.Daily))
		copy(daily, st.Daily)
		for j, i := range idx {
			daily[i].Visitors = counts[j]
		}
		st.Daily = daily
	}
	st.HasVisitors = true
	return st, nil
}
