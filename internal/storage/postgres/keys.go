package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aminshahid573/url-shortener/internal/auth"
)

type KeyStore struct {
	pool *pgxpool.Pool
}

func NewKeyStore(pool *pgxpool.Pool) *KeyStore {
	return &KeyStore{pool: pool}
}

func (s *KeyStore) CreateKey(ctx context.Context, k auth.Key) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO api_keys (id, name, secret_hash, created_at) VALUES ($1, $2, $3, $4)`,
		k.ID, k.Name, k.SecretHash, k.CreatedAt,
	)
	if isPgError(err, codeUniqueViolation) {
		return auth.ErrIDTaken
	}
	if err != nil {
		return fmt.Errorf("insert api key: %w", err)
	}
	return nil
}

const keyColumns = `id, name, secret_hash, created_at, revoked_at`

func scanKey(row pgx.Row) (auth.Key, error) {
	var (
		k         auth.Key
		revokedAt *time.Time
	)
	if err := row.Scan(&k.ID, &k.Name, &k.SecretHash, &k.CreatedAt, &revokedAt); err != nil {
		return auth.Key{}, err
	}
	k.CreatedAt = k.CreatedAt.UTC()
	if revokedAt != nil {
		k.RevokedAt = revokedAt.UTC()
	}
	return k, nil
}

func (s *KeyStore) GetKey(ctx context.Context, id string) (auth.Key, error) {
	k, err := scanKey(s.pool.QueryRow(ctx, `SELECT `+keyColumns+` FROM api_keys WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.Key{}, auth.ErrNotFound
	}
	if err != nil {
		return auth.Key{}, fmt.Errorf("select api key: %w", err)
	}
	return k, nil
}

func (s *KeyStore) ListKeys(ctx context.Context) ([]auth.Key, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+keyColumns+` FROM api_keys ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	keys, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (auth.Key, error) {
		return scanKey(row)
	})
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	return keys, nil
}

func (s *KeyStore) RevokeKey(ctx context.Context, id string, at time.Time) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE api_keys SET revoked_at = COALESCE(revoked_at, $2) WHERE id = $1`, id, at)
	if err != nil {
		return fmt.Errorf("revoke api key: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return auth.ErrNotFound
	}
	return nil
}
