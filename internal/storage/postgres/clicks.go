package postgres

import (
	"context"
	"errors"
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

// insertClicks stores raw clicks and folds them into the rollup tables in a
// single statement, so the aggregates can never drift from the raw data.
//
// Clicks for links that no longer exist are skipped, and so are clicks whose
// event ID was already stored; the rollups only count rows that were actually
// inserted, so a redelivered batch changes nothing. Each upsert sorts its
// rows by key so concurrent writers lock rows in the same order and cannot
// deadlock each other.
const insertClicks = `
WITH input AS (
	SELECT * FROM unnest($1::text[], $2::timestamptz[], $3::text[], $4::text[], $5::text[], $6::text[])
		AS c (code, clicked_at, referrer, device, event_id, variant)
),
inserted AS (
	INSERT INTO clicks (code, clicked_at, referrer, device, event_id, variant)
	SELECT i.code, i.clicked_at, i.referrer, i.device, i.event_id, i.variant
	FROM input i
	WHERE EXISTS (SELECT 1 FROM links l WHERE l.code = i.code)
	ON CONFLICT (event_id, clicked_at) DO NOTHING
	RETURNING code, clicked_at, referrer, device, variant
),
totals AS (
	INSERT INTO click_totals AS t (code, clicks, last_clicked_at)
	SELECT code, count(*), max(clicked_at) FROM inserted GROUP BY code ORDER BY code
	ON CONFLICT (code) DO UPDATE
	SET clicks = t.clicks + EXCLUDED.clicks,
	    last_clicked_at = GREATEST(t.last_clicked_at, EXCLUDED.last_clicked_at)
),
daily AS (
	INSERT INTO click_daily AS d (code, day, clicks)
	SELECT code, (clicked_at AT TIME ZONE 'UTC')::date AS day, count(*)
	FROM inserted GROUP BY code, day ORDER BY code, day
	ON CONFLICT (code, day) DO UPDATE SET clicks = d.clicks + EXCLUDED.clicks
),
referrers AS (
	INSERT INTO click_referrers AS r (code, referrer, clicks)
	SELECT code, referrer, count(*) FROM inserted GROUP BY code, referrer ORDER BY code, referrer
	ON CONFLICT (code, referrer) DO UPDATE SET clicks = r.clicks + EXCLUDED.clicks
),
devices AS (
	INSERT INTO click_devices AS v (code, device, clicks)
	SELECT code, device, count(*) FROM inserted GROUP BY code, device ORDER BY code, device
	ON CONFLICT (code, device) DO UPDATE SET clicks = v.clicks + EXCLUDED.clicks
),
variants AS (
	INSERT INTO click_variants AS s (code, variant, clicks)
	SELECT code, variant, count(*) FROM inserted WHERE variant <> ''
	GROUP BY code, variant ORDER BY code, variant
	ON CONFLICT (code, variant) DO UPDATE SET clicks = s.clicks + EXCLUDED.clicks
)
SELECT count(*) FROM inserted`

func (s *ClickStore) SaveClicks(ctx context.Context, clicks []analytics.Click) error {
	if len(clicks) == 0 {
		return nil
	}

	codes := make([]string, len(clicks))
	times := make([]time.Time, len(clicks))
	refs := make([]string, len(clicks))
	devices := make([]string, len(clicks))
	ids := make([]*string, len(clicks))
	variants := make([]string, len(clicks))
	for i, c := range clicks {
		device := c.Device
		if device == "" {
			device = analytics.DeviceOther
		}
		codes[i], times[i], refs[i], devices[i], variants[i] = c.Code, c.At, c.Referrer, device, c.Variant
		if c.ID != "" {
			ids[i] = &clicks[i].ID
		}
	}

	insert := func() error {
		var n int64
		return s.pool.QueryRow(ctx, insertClicks, codes, times, refs, devices, ids, variants).Scan(&n)
	}

	// A link deleted between the existence check and the foreign key check
	// fails the statement; the retry then skips it.
	err := insert()
	if isPgError(err, codeForeignKeyViolation) {
		err = insert()
	}
	if err != nil {
		return fmt.Errorf("insert clicks: %w", err)
	}
	return nil
}

func (s *ClickStore) Stats(ctx context.Context, code string, since time.Time) (_ analytics.Stats, err error) {
	batch := &pgx.Batch{}
	batch.Queue(`SELECT clicks, last_clicked_at FROM click_totals WHERE code = $1`, code)
	batch.Queue(`
		SELECT day, clicks FROM click_daily
		WHERE code = $1 AND day >= $2::date
		ORDER BY day`, code, since.UTC())
	batch.Queue(`
		SELECT referrer, clicks FROM click_referrers
		WHERE code = $1
		ORDER BY clicks DESC, referrer
		LIMIT $2`, code, analytics.TopReferrerLimit)
	batch.Queue(`
		SELECT device, clicks FROM click_devices
		WHERE code = $1
		ORDER BY clicks DESC, device`, code)
	batch.Queue(`SELECT variant, clicks FROM click_variants WHERE code = $1 ORDER BY variant`, code)

	results := s.pool.SendBatch(ctx, batch)
	defer func() {
		if cerr := results.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("close batch: %w", cerr)
		}
	}()

	var stats analytics.Stats
	err = results.QueryRow().Scan(&stats.Total, &stats.LastClickAt)
	switch {
	case err == nil:
		stats.LastClickAt = stats.LastClickAt.UTC()
	case errors.Is(err, pgx.ErrNoRows):
		// No clicks yet.
	default:
		return analytics.Stats{}, fmt.Errorf("click totals: %w", err)
	}

	rows, err := results.Query()
	if err != nil {
		return analytics.Stats{}, fmt.Errorf("daily clicks: %w", err)
	}
	stats.Daily, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (analytics.DailyCount, error) {
		var d analytics.DailyCount
		err := row.Scan(&d.Date, &d.Clicks)
		d.Date = time.Date(d.Date.Year(), d.Date.Month(), d.Date.Day(), 0, 0, 0, 0, time.UTC)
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

	rows, err = results.Query()
	if err != nil {
		return analytics.Stats{}, fmt.Errorf("devices: %w", err)
	}
	stats.Devices, err = pgx.CollectRows(rows, pgx.RowToStructByPos[analytics.DeviceCount])
	if err != nil {
		return analytics.Stats{}, fmt.Errorf("devices: %w", err)
	}

	rows, err = results.Query()
	if err != nil {
		return analytics.Stats{}, fmt.Errorf("variants: %w", err)
	}
	stats.Variants, err = pgx.CollectRows(rows, pgx.RowToStructByPos[analytics.VariantCount])
	if err != nil {
		return analytics.Stats{}, fmt.Errorf("variants: %w", err)
	}
	return stats, nil
}
