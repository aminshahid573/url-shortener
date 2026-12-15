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

func (s *LinkStore) Get(ctx context.Context, code string) (shortener.Link, error) {
	var (
		link      shortener.Link
		expiresAt *time.Time
		ownerID   *string
	)
	err := s.pool.QueryRow(ctx,
		`SELECT code, url, created_at, expires_at, owner_id FROM links WHERE code = $1`, code,
	).Scan(&link.Code, &link.URL, &link.CreatedAt, &expiresAt, &ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return shortener.Link{}, shortener.ErrNotFound
	}
	if err != nil {
		return shortener.Link{}, fmt.Errorf("select link: %w", err)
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
