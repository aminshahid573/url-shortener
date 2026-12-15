package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aminshahid573/url-shortener/internal/analytics"
)

type ClickStore struct {
	pool *pgxpool.Pool
}

func NewClickStore(pool *pgxpool.Pool) *ClickStore {
	return &ClickStore{pool: pool}
}

// Clicks for links that no longer exist are skipped. A link deleted between
// the existence check and the foreign key check can still fail the insert,
// so that case is retried once.
const insertClicks = `
INSERT INTO clicks (code, clicked_at, referrer)
SELECT c.code, c.clicked_at, c.referrer
FROM unnest($1::text[], $2::timestamptz[], $3::text[]) AS c (code, clicked_at, referrer)
WHERE EXISTS (SELECT 1 FROM links l WHERE l.code = c.code)`

func (s *ClickStore) SaveClicks(ctx context.Context, clicks []analytics.Click) error {
	if len(clicks) == 0 {
		return nil
	}

	codes := make([]string, len(clicks))
	times := make([]time.Time, len(clicks))
	refs := make([]string, len(clicks))
	for i, c := range clicks {
		codes[i], times[i], refs[i] = c.Code, c.At, c.Referrer
	}

	_, err := s.pool.Exec(ctx, insertClicks, codes, times, refs)
	if isPgError(err, codeForeignKeyViolation) {
		_, err = s.pool.Exec(ctx, insertClicks, codes, times, refs)
	}
	if err != nil {
		return fmt.Errorf("insert clicks: %w", err)
	}
	return nil
}

func (s *ClickStore) Stats(ctx context.Context, code string, since time.Time) (_ analytics.Stats, err error) {
	batch := &pgx.Batch{}
	batch.Queue(`SELECT count(*), max(clicked_at) FROM clicks WHERE code = $1`, code)
	batch.Queue(`
		SELECT date_trunc('day', clicked_at, 'UTC') AS day, count(*)
		FROM clicks
		WHERE code = $1 AND clicked_at >= $2
		GROUP BY day
		ORDER BY day`, code, since)
	batch.Queue(`
		SELECT referrer, count(*) AS n
		FROM clicks
		WHERE code = $1
		GROUP BY referrer
		ORDER BY n DESC, referrer
		LIMIT $2`, code, analytics.TopReferrerLimit)

	results := s.pool.SendBatch(ctx, batch)
	defer func() {
		if cerr := results.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("close batch: %w", cerr)
		}
	}()

	var (
		stats analytics.Stats
		last  *time.Time
	)
	if err := results.QueryRow().Scan(&stats.Total, &last); err != nil {
		return analytics.Stats{}, fmt.Errorf("click totals: %w", err)
	}
	if last != nil {
		stats.LastClickAt = last.UTC()
	}

	rows, err := results.Query()
	if err != nil {
		return analytics.Stats{}, fmt.Errorf("daily clicks: %w", err)
	}
	stats.Daily, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (analytics.DailyCount, error) {
		var d analytics.DailyCount
		err := row.Scan(&d.Date, &d.Clicks)
		d.Date = d.Date.UTC()
		return d, err
	})
	if err != nil {
		return analytics.Stats{}, fmt.Errorf("daily clicks: %w", err)
	}

	rows, err = results.Query()
	if err != nil {
		return analytics.Stats{}, fmt.Errorf("top referrers: %w", err)
	}
	stats.TopReferrers, err = pgx.CollectRows(rows, pgx.RowToStructByPos[analytics.ReferrerCount])
	if err != nil {
		return analytics.Stats{}, fmt.Errorf("top referrers: %w", err)
	}
	return stats, nil
}
