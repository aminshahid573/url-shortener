package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aminshahid573/url-shortener/internal/adminweb"
	"github.com/aminshahid573/url-shortener/internal/analytics"
	"github.com/aminshahid573/url-shortener/internal/shortener"
)

// Insights answers the admin panel's questions across all links and owners.
type Insights struct {
	pool *pgxpool.Pool
}

func NewInsights(pool *pgxpool.Pool) *Insights {
	return &Insights{pool: pool}
}

func (s *Insights) Overview(ctx context.Context, now time.Time, days int) (adminweb.Overview, error) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	since := today.AddDate(0, 0, -(days - 1))

	batch := &pgx.Batch{}
	batch.Queue(`
		SELECT count(*),
		       count(*) FILTER (WHERE created_at >= $1),
		       count(*) FILTER (WHERE disabled_at IS NOT NULL)
		FROM links`, now.Add(-24*time.Hour))
	batch.Queue(`SELECT count(*) FROM api_keys WHERE revoked_at IS NULL`)
	batch.Queue(`
		SELECT day, sum(clicks)::bigint FROM click_daily
		WHERE day >= $1::date
		GROUP BY day ORDER BY day`, since)
	batch.Queue(`
		SELECT d.code, l.url, sum(d.clicks)::bigint AS clicks
		FROM click_daily d JOIN links l ON l.code = d.code
		WHERE d.day >= $1::date
		GROUP BY d.code, l.url
		ORDER BY clicks DESC, d.code
		LIMIT 10`, today.AddDate(0, 0, -6))

	results := s.pool.SendBatch(ctx, batch)
	defer func() { _ = results.Close() }()

	var o adminweb.Overview
	if err := results.QueryRow().Scan(&o.Links, &o.LinksLastDay, &o.DisabledLinks); err != nil {
		return adminweb.Overview{}, fmt.Errorf("count links: %w", err)
	}
	if err := results.QueryRow().Scan(&o.ActiveKeys); err != nil {
		return adminweb.Overview{}, fmt.Errorf("count keys: %w", err)
	}

	rows, err := results.Query()
	if err != nil {
		return adminweb.Overview{}, fmt.Errorf("daily clicks: %w", err)
	}
	sparse, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (analytics.DailyCount, error) {
		var d analytics.DailyCount
		err := row.Scan(&d.Date, &d.Clicks)
		d.Date = time.Date(d.Date.Year(), d.Date.Month(), d.Date.Day(), 0, 0, 0, 0, time.UTC)
		return d, err
	})
	if err != nil {
		return adminweb.Overview{}, fmt.Errorf("daily clicks: %w", err)
	}
	o.Daily = analytics.FillDays(sparse, since, days)
	for _, d := range o.Daily {
		o.ClicksInRange += d.Clicks
	}
	if n := len(o.Daily); n > 0 {
		o.ClicksToday = o.Daily[n-1].Clicks
	}

	rows, err = results.Query()
	if err != nil {
		return adminweb.Overview{}, fmt.Errorf("top links: %w", err)
	}
	o.TopLinks, err = pgx.CollectRows(rows, pgx.RowToStructByPos[adminweb.TopLink])
	if err != nil {
		return adminweb.Overview{}, fmt.Errorf("top links: %w", err)
	}
	return o, nil
}

// SearchLinks matches the start of the code or any part of the destination
// URL, newest first. The URL match cannot use an index, so it is meant for an
// operator looking something up, not for heavy traffic.
func (s *Insights) SearchLinks(ctx context.Context, query string, after shortener.Position, limit int) ([]shortener.Link, error) {
	pattern := escapeLike(strings.TrimSpace(query))
	var (
		rows pgx.Rows
		err  error
	)
	if after.IsZero() {
		rows, err = s.pool.Query(ctx, `
			SELECT `+linkColumns+` FROM links
			WHERE $1 = '' OR code LIKE $1 || '%' OR url ILIKE '%' || $1 || '%'
			ORDER BY created_at DESC, code DESC
			LIMIT $2`, pattern, limit)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT `+linkColumns+` FROM links
			WHERE ($1 = '' OR code LIKE $1 || '%' OR url ILIKE '%' || $1 || '%')
			  AND (created_at, code) < ($2, $3)
			ORDER BY created_at DESC, code DESC
			LIMIT $4`, pattern, after.CreatedAt, after.Code, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("search links: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (shortener.Link, error) { return scanLink(row) })
}

// escapeLike makes % and _ in user input match literally.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
