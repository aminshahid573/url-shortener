package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aminshahid573/url-shortener/internal/admin"
)

type AdminStore struct {
	pool *pgxpool.Pool
}

func NewAdminStore(pool *pgxpool.Pool) *AdminStore {
	return &AdminStore{pool: pool}
}

const userColumns = `id, username, password_hash, created_at, last_login_at`

func scanUser(row pgx.Row) (admin.User, error) {
	var (
		u         admin.User
		lastLogin *time.Time
	)
	if err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt, &lastLogin); err != nil {
		return admin.User{}, err
	}
	u.CreatedAt = u.CreatedAt.UTC()
	if lastLogin != nil {
		u.LastLoginAt = lastLogin.UTC()
	}
	return u, nil
}

func (s *AdminStore) CreateUser(ctx context.Context, u admin.User) (admin.User, error) {
	created, err := scanUser(s.pool.QueryRow(ctx,
		`INSERT INTO admin_users (username, password_hash, created_at) VALUES ($1, $2, $3) RETURNING `+userColumns,
		u.Username, u.PasswordHash, u.CreatedAt,
	))
	if isPgError(err, codeUniqueViolation) {
		return admin.User{}, admin.ErrUserExists
	}
	if err != nil {
		return admin.User{}, fmt.Errorf("insert admin user: %w", err)
	}
	return created, nil
}

func (s *AdminStore) GetUser(ctx context.Context, username string) (admin.User, error) {
	u, err := scanUser(s.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM admin_users WHERE username = $1`, username))
	if errors.Is(err, pgx.ErrNoRows) {
		return admin.User{}, admin.ErrNotFound
	}
	if err != nil {
		return admin.User{}, fmt.Errorf("select admin user: %w", err)
	}
	return u, nil
}

func (s *AdminStore) ListUsers(ctx context.Context) ([]admin.User, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+userColumns+` FROM admin_users ORDER BY username`)
	if err != nil {
		return nil, fmt.Errorf("list admin users: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (admin.User, error) { return scanUser(row) })
}

func (s *AdminStore) DeleteUser(ctx context.Context, username string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM admin_users WHERE username = $1`, username)
	if err != nil {
		return fmt.Errorf("delete admin user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return admin.ErrNotFound
	}
	return nil
}

func (s *AdminStore) SetPassword(ctx context.Context, username, hash string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE admin_users SET password_hash = $2 WHERE username = $1`, username, hash)
	if err != nil {
		return fmt.Errorf("set admin password: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return admin.ErrNotFound
	}
	return nil
}

func (s *AdminStore) RecordLogin(ctx context.Context, userID int64, at time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE admin_users SET last_login_at = $2 WHERE id = $1`, userID, at)
	return err
}

func (s *AdminStore) CreateSession(ctx context.Context, sess admin.Session) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO admin_sessions (id_hash, user_id, csrf_token, created_at, expires_at) VALUES ($1, $2, $3, $4, $5)`,
		sess.IDHash, sess.UserID, sess.CSRFToken, sess.CreatedAt, sess.ExpiresAt,
	)
	return err
}

func (s *AdminStore) GetSession(ctx context.Context, idHash string) (admin.Session, error) {
	var sess admin.Session
	err := s.pool.QueryRow(ctx, `
		SELECT s.id_hash, s.user_id, u.username, s.csrf_token, s.created_at, s.expires_at
		FROM admin_sessions s JOIN admin_users u ON u.id = s.user_id
		WHERE s.id_hash = $1`, idHash,
	).Scan(&sess.IDHash, &sess.UserID, &sess.Username, &sess.CSRFToken, &sess.CreatedAt, &sess.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return admin.Session{}, admin.ErrNotFound
	}
	if err != nil {
		return admin.Session{}, fmt.Errorf("select session: %w", err)
	}
	return sess, nil
}

func (s *AdminStore) DeleteSession(ctx context.Context, idHash string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM admin_sessions WHERE id_hash = $1`, idHash)
	return err
}

func (s *AdminStore) DeleteUserSessions(ctx context.Context, userID int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM admin_sessions WHERE user_id = $1`, userID)
	return err
}

func (s *AdminStore) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM admin_sessions WHERE expires_at <= $1`, now)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *AdminStore) AddAudit(ctx context.Context, e admin.AuditEntry) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO audit_log (at, actor, action, target, detail, ip) VALUES ($1, $2, $3, $4, $5, $6)`,
		e.At, e.Actor, e.Action, e.Target, e.Detail, e.IP,
	)
	return err
}

func (s *AdminStore) ListAudit(ctx context.Context, beforeID int64, limit int) ([]admin.AuditEntry, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, at, actor, action, target, detail, ip FROM audit_log
		WHERE $1 = 0 OR id < $1
		ORDER BY id DESC
		LIMIT $2`, beforeID, limit)
	if err != nil {
		return nil, fmt.Errorf("list audit log: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (admin.AuditEntry, error) {
		var e admin.AuditEntry
		err := row.Scan(&e.ID, &e.At, &e.Actor, &e.Action, &e.Target, &e.Detail, &e.IP)
		e.At = e.At.UTC()
		return e, err
	})
}
