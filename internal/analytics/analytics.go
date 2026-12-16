// Package analytics records link clicks and reports aggregated statistics.
package analytics

import (
	"context"
	"time"
)

// Click is a single visit to a short link. Client IPs are deliberately not kept.
type Click struct {
	// ID identifies a click delivered through a queue. Stores skip clicks
	// whose ID they have already saved, so redelivery is harmless. Empty
	// for clicks that are not deduplicated.
	ID   string
	Code string
	At   time.Time
	// Referrer is the host of the referring page, or empty for direct visits.
	Referrer string
	// Device is one of the Device constants.
	Device string
	// Bot marks crawlers and link preview fetchers. They are counted
	// separately and never stored.
	Bot bool
	// Visitor is an anonymous ID that is only used to count unique
	// visitors. It is never stored with the click. Empty when unknown.
	Visitor string
	// Variant names the destination a split link sent the visitor to.
	// Empty for ordinary links.
	Variant string
}

type DailyCount struct {
	Date   time.Time
	Clicks int64
	// Visitors is the number of distinct visitors that day. It is only
	// meaningful when Stats.HasVisitors is set.
	Visitors int64
}

type ReferrerCount struct {
	Referrer string
	Clicks   int64
}

type DeviceCount struct {
	Device string
	Clicks int64
}

type VariantCount struct {
	Variant string
	Clicks  int64
}

type Stats struct {
	Total        int64
	LastClickAt  time.Time
	Daily        []DailyCount
	TopReferrers []ReferrerCount
	Devices      []DeviceCount
	// Variants counts clicks per variant of a split link, by name.
	Variants []VariantCount
	// HasVisitors reports whether Daily includes unique visitor counts.
	// It is false when visitor counting is off or was unavailable.
	HasVisitors bool
}

// Store persists clicks and aggregates them.
//
// Stats returns the all-time total and last click, daily counts for days on or
// after since (days without clicks may be omitted), and the most common referrers.
// SaveClicks must not keep a reference to the slice after it returns.
type Store interface {
	SaveClicks(ctx context.Context, clicks []Click) error
	Stats(ctx context.Context, code string, since time.Time) (Stats, error)
}

const (
	MaxDays          = 365
	TopReferrerLimit = 10
)

// Reader serves statistics with a complete, zero-filled daily series.
type Reader struct {
	store Store
	now   func() time.Time
}

func NewReader(store Store) *Reader {
	return &Reader{store: store, now: time.Now}
}

// Stats returns statistics for the last days days, including today (UTC).
func (r *Reader) Stats(ctx context.Context, code string, days int) (Stats, error) {
	days = min(max(days, 1), MaxDays)
	today := truncateDay(r.now())
	since := today.AddDate(0, 0, -(days - 1))

	s, err := r.store.Stats(ctx, code, since)
	if err != nil {
		return Stats{}, err
	}
	s.Daily = FillDays(s.Daily, since, days)
	return s, nil
}

func truncateDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// FillDays turns sparse daily counts into one entry per day, starting at since.
func FillDays(sparse []DailyCount, since time.Time, days int) []DailyCount {
	byDay := make(map[time.Time]DailyCount, len(sparse))
	for _, c := range sparse {
		day := truncateDay(c.Date)
		sum := byDay[day]
		sum.Clicks += c.Clicks
		sum.Visitors += c.Visitors
		byDay[day] = sum
	}

	out := make([]DailyCount, days)
	for i := range days {
		day := since.AddDate(0, 0, i)
		c := byDay[day]
		out[i] = DailyCount{Date: day, Clicks: c.Clicks, Visitors: c.Visitors}
	}
	return out
}
