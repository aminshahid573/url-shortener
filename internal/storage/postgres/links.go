package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aminshahid573/url-shortener/internal/shortener"
)

const (
	codeUniqueViolation     = "23505"
	codeForeignKeyViolation = "23503"
)

type LinkStore struct {
	pool *pgxpool.Pool
}

func NewLinkStore(pool *pgxpool.Pool) *LinkStore {
	return &LinkStore{pool: pool}
}

func (s *LinkStore) Create(ctx context.Context, link shortener.Link) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO links (code, url, created_at, expires_at, owner_id) VALUES ($1, $2, $3, $4, $5)`,
		link.Code, link.URL, link.CreatedAt, nullTime(link.ExpiresAt), nullString(link.OwnerID),
	)
	if isPgError(err, codeUniqueViolation) {
		return shortener.ErrCodeTaken
	}
	if err != nil {
		return fmt.Errorf("insert link: %w", err)
	}
	return nil
}

const linkColumns = `code, url, created_at, expires_at, owner_id`

func scanLink(row pgx.Row) (shortener.Link, error) {
	var (
		link      shortener.Link
		expiresAt *time.Time
		ownerID   *string
	)
	if err := row.Scan(&link.Code, &link.URL, &link.CreatedAt, &expiresAt, &ownerID); err != nil {
		return shortener.Link{}, err
	}
	link.CreatedAt = link.CreatedAt.UTC()
	if expiresAt != nil {
		link.ExpiresAt = expiresAt.UTC()
	}
	if ownerID != nil {
		link.OwnerID = *ownerID
	}
	return link, nil
}

func (s *LinkStore) Get(ctx context.Context, code string) (shortener.Link, error) {
	link, err := scanLink(s.pool.QueryRow(ctx, `SELECT `+linkColumns+` FROM links WHERE code = $1`, code))
	if errors.Is(err, pgx.ErrNoRows) {
		return shortener.Link{}, shortener.ErrNotFound
	}
	if err != nil {
		return shortener.Link{}, fmt.Errorf("select link: %w", err)
	}
	return link, nil
}

func (s *LinkStore) Update(ctx context.Context, code, ownerID string, u shortener.Update) (shortener.Link, error) {
	link, err := scanLink(s.pool.QueryRow(ctx, `
		UPDATE links SET
			url        = COALESCE($3, url),
			expires_at = CASE WHEN $4 THEN NULL ELSE COALESCE($5, expires_at) END
		WHERE code = $1 AND owner_id IS NOT DISTINCT FROM $2
		RETURNING `+linkColumns,
		code, nullString(ownerID), u.URL, u.ClearExpiry, u.ExpiresAt,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return shortener.Link{}, shortener.ErrNotFound
	}
	if err != nil {
		return shortener.Link{}, fmt.Errorf("update link: %w", err)
	}
	return link, nil
}

func (s *LinkStore) List(ctx context.Context, ownerID string, after shortener.Position, limit int) ([]shortener.Link, error) {
	// The row comparison matches the index order, so each page is a single
	// index range scan no matter how deep into the list it is.
	var (
		rows pgx.Rows
		err  error
	)
	if after.IsZero() {
		rows, err = s.pool.Query(ctx, `
			SELECT `+linkColumns+` FROM links
			WHERE owner_id IS NOT DISTINCT FROM $1
			ORDER BY created_at DESC, code DESC
			LIMIT $2`, nullString(ownerID), limit)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT `+linkColumns+` FROM links
			WHERE owner_id IS NOT DISTINCT FROM $1 AND (created_at, code) < ($2, $3)
			ORDER BY created_at DESC, code DESC
			LIMIT $4`, nullString(ownerID), after.CreatedAt, after.Code, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("list links: %w", err)
	}
	links, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (shortener.Link, error) {
		return scanLink(row)
	})
	if err != nil {
		return nil, fmt.Errorf("list links: %w", err)
	}
	return links, nil
}

func (s *LinkStore) Delete(ctx context.Context, code, ownerID string) error {
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM links WHERE code = $1 AND owner_id IS NOT DISTINCT FROM $2`,
		code, nullString(ownerID),
	)
	if err != nil {
		return fmt.Errorf("delete link: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return shortener.ErrNotFound
	}
	return nil
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func nullString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func isPgError(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}
