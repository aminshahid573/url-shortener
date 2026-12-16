// Package admin handles administrator accounts, their login sessions and
// the audit log of what they change.
package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	ErrNotFound           = errors.New("not found")
	ErrUserExists         = errors.New("username already exists")
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrSessionExpired     = errors.New("session expired")
)

type User struct {
	ID           int64
	Username     string
	PasswordHash string
	CreatedAt    time.Time
	LastLoginAt  time.Time
}

// Session is a logged-in browser. Only a hash of the cookie value is stored,
// so a leaked database does not hand out working sessions.
type Session struct {
	IDHash    string
	UserID    int64
	Username  string
	CSRFToken string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// AuditEntry records one change made by an administrator.
type AuditEntry struct {
	ID     int64
	At     time.Time
	Actor  string
	Action string
	Target string
	Detail string
	IP     string
}

type Store interface {
	CreateUser(ctx context.Context, u User) (User, error)
	GetUser(ctx context.Context, username string) (User, error)
	ListUsers(ctx context.Context) ([]User, error)
	DeleteUser(ctx context.Context, username string) error
	SetPassword(ctx context.Context, username, hash string) error
	RecordLogin(ctx context.Context, userID int64, at time.Time) error

	CreateSession(ctx context.Context, s Session) error
	GetSession(ctx context.Context, idHash string) (Session, error)
	DeleteSession(ctx context.Context, idHash string) error
	DeleteUserSessions(ctx context.Context, userID int64) error
	DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error)

	AddAudit(ctx context.Context, e AuditEntry) error
	// ListAudit returns entries newest first. A beforeID of 0 starts at the newest.
	ListAudit(ctx context.Context, beforeID int64, limit int) ([]AuditEntry, error)
}

const SessionTTL = 12 * time.Hour

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,31}$`)

type Service struct {
	store Store
	now   func() time.Time
	// dummyHash is checked when a username does not exist, so a failed login
	// takes the same time either way and does not reveal valid usernames.
	dummyHash string
}

func NewService(store Store) (*Service, error) {
	dummy, err := HashPassword("not-a-real-password-for-timing")
	if err != nil {
		return nil, err
	}
	return &Service{store: store, now: time.Now, dummyHash: dummy}, nil
}

func (s *Service) CreateUser(ctx context.Context, username, password string) (User, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if !usernamePattern.MatchString(username) {
		return User{}, errors.New("username must be 3 to 32 characters: lowercase letters, digits, '.', '_' or '-'")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}
	return s.store.CreateUser(ctx, User{Username: username, PasswordHash: hash, CreatedAt: s.now().UTC()})
}

// SetPassword changes a password and signs the user out everywhere.
func (s *Service) SetPassword(ctx context.Context, username, password string) error {
	u, err := s.store.GetUser(ctx, strings.ToLower(username))
	if err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	if err := s.store.SetPassword(ctx, u.Username, hash); err != nil {
		return err
	}
	return s.store.DeleteUserSessions(ctx, u.ID)
}

func (s *Service) ListUsers(ctx context.Context) ([]User, error) {
	return s.store.ListUsers(ctx)
}

func (s *Service) DeleteUser(ctx context.Context, username string) error {
	return s.store.DeleteUser(ctx, strings.ToLower(username))
}

// Login checks the credentials and starts a session. The returned token goes
// into the session cookie.
func (s *Service) Login(ctx context.Context, username, password string) (token string, sess Session, err error) {
	u, err := s.store.GetUser(ctx, strings.ToLower(strings.TrimSpace(username)))
	if errors.Is(err, ErrNotFound) {
		_, _ = CheckPassword(s.dummyHash, password)
		return "", Session{}, ErrInvalidCredentials
	}
	if err != nil {
		return "", Session{}, err
	}
	ok, err := CheckPassword(u.PasswordHash, password)
	if err != nil {
		return "", Session{}, err
	}
	if !ok {
		return "", Session{}, ErrInvalidCredentials
	}

	token, err = randomToken()
	if err != nil {
		return "", Session{}, err
	}
	csrf, err := randomToken()
	if err != nil {
		return "", Session{}, err
	}
	now := s.now().UTC()
	sess = Session{
		IDHash:    hashToken(token),
		UserID:    u.ID,
		Username:  u.Username,
		CSRFToken: csrf,
		CreatedAt: now,
		ExpiresAt: now.Add(SessionTTL),
	}
	if err := s.store.CreateSession(ctx, sess); err != nil {
		return "", Session{}, fmt.Errorf("create session: %w", err)
	}
	if err := s.store.RecordLogin(ctx, u.ID, now); err != nil {
		return "", Session{}, fmt.Errorf("record login: %w", err)
	}
	return token, sess, nil
}

// Authenticate returns the session for a cookie value.
func (s *Service) Authenticate(ctx context.Context, token string) (Session, error) {
	if token == "" {
		return Session{}, ErrNotFound
	}
	sess, err := s.store.GetSession(ctx, hashToken(token))
	if err != nil {
		return Session{}, err
	}
	if !s.now().Before(sess.ExpiresAt) {
		_ = s.store.DeleteSession(ctx, sess.IDHash)
		return Session{}, ErrSessionExpired
	}
	return sess, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.store.DeleteSession(ctx, hashToken(token))
}

// CleanupSessions removes expired sessions. Run it periodically.
func (s *Service) CleanupSessions(ctx context.Context) (int64, error) {
	return s.store.DeleteExpiredSessions(ctx, s.now())
}

func (s *Service) Audit(ctx context.Context, actor, action, target, detail, ip string) error {
	return s.store.AddAudit(ctx, AuditEntry{
		At:     s.now().UTC(),
		Actor:  actor,
		Action: action,
		Target: target,
		Detail: detail,
		IP:     ip,
	})
}

func (s *Service) AuditLog(ctx context.Context, beforeID int64, limit int) ([]AuditEntry, error) {
	return s.store.ListAudit(ctx, beforeID, limit)
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
