package postgres

import (
	"context"
	"encoding/json"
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

// storedVariant is how a variant is kept in the links.variants column.
type storedVariant struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Weight int    `json:"weight"`
}

// encodeVariants returns nil, stored as NULL, for a link without variants.
func encodeVariants(vs []shortener.Variant) ([]byte, error) {
	if len(vs) == 0 {
		return nil, nil
	}
	stored := make([]storedVariant, len(vs))
	for i, v := range vs {
		stored[i] = storedVariant(v)
	}
	return json.Marshal(stored)
}

func decodeVariants(raw []byte) ([]shortener.Variant, error) {
	if raw == nil {
		return nil, nil
	}
	var stored []storedVariant
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, fmt.Errorf("decode variants: %w", err)
	}
	if len(stored) == 0 {
		return nil, nil
	}
	vs := make([]shortener.Variant, len(stored))
	for i, v := range stored {
		vs[i] = shortener.Variant(v)
	}
	return vs, nil
}

func (s *LinkStore) Create(ctx context.Context, link shortener.Link) error {
	variants, err := encodeVariants(link.Variants)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx,
		`INSERT INTO links (code, url, created_at, expires_at, owner_id, variants) VALUES ($1, $2, $3, $4, $5, $6)`,
		link.Code, link.URL, link.CreatedAt, nullTime(link.ExpiresAt), nullString(link.OwnerID), variants,
	)
	if isPgError(err, codeUniqueViolation) {
		return shortener.ErrCodeTaken
	}
	if err != nil {
		return fmt.Errorf("insert link: %w", err)
	}
	return nil
}

const linkColumns = `code, url, created_at, expires_at, owner_id, disabled_at, variants`

func scanLink(row pgx.Row) (shortener.Link, error) {
	var (
		link       shortener.Link
		expiresAt  *time.Time
		ownerID    *string
		disabledAt *time.Time
		variants   []byte
	)
	if err := row.Scan(&link.Code, &link.URL, &link.CreatedAt, &expiresAt, &ownerID, &disabledAt, &variants); err != nil {
		return shortener.Link{}, err
	}
	vs, err := decodeVariants(variants)
	if err != nil {
		return shortener.Link{}, err
	}
	link.Variants = vs
	link.CreatedAt = link.CreatedAt.UTC()
	if expiresAt != nil {
		link.ExpiresAt = expiresAt.UTC()
	}
	if ownerID != nil {
		link.OwnerID = *ownerID
	}
	if disabledAt != nil {
		link.DisabledAt = disabledAt.UTC()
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
	// A new URL replaces any variants; new variants also set the URL.
	url := u.URL
	setVariants := u.URL != nil || u.Variants != nil
	var variants []byte
	if u.Variants != nil && len(*u.Variants) > 0 {
		var err error
		if variants, err = encodeVariants(*u.Variants); err != nil {
			return shortener.Link{}, err
		}
		url = &(*u.Variants)[0].URL
	}

	link, err := scanLink(s.pool.QueryRow(ctx, `
		UPDATE links SET
			url        = COALESCE($3, url),
			expires_at = CASE WHEN $4 THEN NULL ELSE COALESCE($5, expires_at) END,
			variants   = CASE WHEN $6 THEN $7::jsonb ELSE variants END
		WHERE code = $1 AND owner_id IS NOT DISTINCT FROM $2
		RETURNING `+linkColumns,
		code, nullString(ownerID), url, u.ClearExpiry, u.ExpiresAt, setVariants, variants,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return shortener.Link{}, shortener.ErrNotFound
	}
	if err != nil {
		return shortener.Link{}, fmt.Errorf("update link: %w", err)
	}
	return link, nil
}

func (s *LinkStore) SetDisabled(ctx context.Context, code string, at time.Time) (shortener.Link, error) {
	link, err := scanLink(s.pool.QueryRow(ctx,
		`UPDATE links SET disabled_at = $2 WHERE code = $1 RETURNING `+linkColumns,
		code, nullTime(at),
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return shortener.Link{}, shortener.ErrNotFound
	}
	if err != nil {
		return shortener.Link{}, fmt.Errorf("set link disabled: %w", err)
	}
	return link, nil
}

func (s *LinkStore) ForceDelete(ctx context.Context, code string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM links WHERE code = $1`, code)
	if err != nil {
		return fmt.Errorf("delete link: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return shortener.ErrNotFound
	}
	return nil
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
