package memory

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/aminshahid573/url-shortener/internal/analytics"
)

type linkClicks struct {
	total     int64
	last      time.Time
	daily     map[time.Time]int64
	referrers map[string]int64
	devices   map[string]int64
	variants  map[string]int64
}

// ClickStore keeps aggregated click counters rather than individual clicks.
type ClickStore struct {
	mu    sync.RWMutex
	links map[string]*linkClicks
	seen  map[string]struct{}
}

func NewClickStore() *ClickStore {
	return &ClickStore{links: make(map[string]*linkClicks), seen: make(map[string]struct{})}
}

func (s *ClickStore) SaveClicks(_ context.Context, clicks []analytics.Click) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, c := range clicks {
		if c.ID != "" {
			if _, dup := s.seen[c.ID]; dup {
				continue
			}
			s.seen[c.ID] = struct{}{}
		}
		lc, ok := s.links[c.Code]
		if !ok {
			lc = &linkClicks{
				daily:     make(map[time.Time]int64),
				referrers: make(map[string]int64),
				devices:   make(map[string]int64),
				variants:  make(map[string]int64),
			}
			s.links[c.Code] = lc
		}
		lc.total++
		if c.At.After(lc.last) {
			lc.last = c.At
		}
		lc.daily[day(c.At)]++
		lc.referrers[c.Referrer]++
		lc.devices[deviceOrOther(c.Device)]++
		if c.Variant != "" {
			lc.variants[c.Variant]++
		}
	}
	return nil
}

func (s *ClickStore) Stats(_ context.Context, code string, since time.Time) (analytics.Stats, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	lc, ok := s.links[code]
	if !ok {
		return analytics.Stats{}, nil
	}

	stats := analytics.Stats{Total: lc.total, LastClickAt: lc.last}
	for d, n := range lc.daily {
		if !d.Before(since) {
			stats.Daily = append(stats.Daily, analytics.DailyCount{Date: d, Clicks: n})
		}
	}
	slices.SortFunc(stats.Daily, func(a, b analytics.DailyCount) int { return a.Date.Compare(b.Date) })

	for ref, n := range lc.referrers {
		stats.TopReferrers = append(stats.TopReferrers, analytics.ReferrerCount{Referrer: ref, Clicks: n})
	}
	slices.SortFunc(stats.TopReferrers, func(a, b analytics.ReferrerCount) int {
		if c := cmp.Compare(b.Clicks, a.Clicks); c != 0 {
			return c
		}
		return cmp.Compare(a.Referrer, b.Referrer)
	})
	if len(stats.TopReferrers) > analytics.TopReferrerLimit {
		stats.TopReferrers = stats.TopReferrers[:analytics.TopReferrerLimit]
	}

	for d, n := range lc.devices {
		stats.Devices = append(stats.Devices, analytics.DeviceCount{Device: d, Clicks: n})
	}
	slices.SortFunc(stats.Devices, func(a, b analytics.DeviceCount) int {
		if c := cmp.Compare(b.Clicks, a.Clicks); c != 0 {
			return c
		}
		return cmp.Compare(a.Device, b.Device)
	})

	for v, n := range lc.variants {
		stats.Variants = append(stats.Variants, analytics.VariantCount{Variant: v, Clicks: n})
	}
	slices.SortFunc(stats.Variants, func(a, b analytics.VariantCount) int { return cmp.Compare(a.Variant, b.Variant) })
	return stats, nil
}

func deviceOrOther(d string) string {
	if d == "" {
		return analytics.DeviceOther
	}
	return d
}

func day(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
