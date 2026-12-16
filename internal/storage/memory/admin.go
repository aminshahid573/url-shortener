package memory

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/aminshahid573/url-shortener/internal/admin"
)

// AdminStore keeps administrators, sessions and the audit log in memory. It
// is used in tests; the admin panel itself requires PostgreSQL.
type AdminStore struct {
	mu       sync.Mutex
	nextID   int64
	users    map[string]admin.User
	sessions map[string]admin.Session
	audit    []admin.AuditEntry
}

func NewAdminStore() *AdminStore {
	return &AdminStore{users: make(map[string]admin.User), sessions: make(map[string]admin.Session)}
}

func (s *AdminStore) CreateUser(_ context.Context, u admin.User) (admin.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[u.Username]; ok {
		return admin.User{}, admin.ErrUserExists
	}
	s.nextID++
	u.ID = s.nextID
	s.users[u.Username] = u
	return u, nil
}

func (s *AdminStore) GetUser(_ context.Context, username string) (admin.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[username]
	if !ok {
		return admin.User{}, admin.ErrNotFound
	}
	return u, nil
}

func (s *AdminStore) ListUsers(context.Context) ([]admin.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]admin.User, 0, len(s.users))
	for _, u := range s.users {
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b admin.User) int { return cmp.Compare(a.Username, b.Username) })
	return out, nil
}

func (s *AdminStore) DeleteUser(_ context.Context, username string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[username]
	if !ok {
		return admin.ErrNotFound
	}
	delete(s.users, username)
	for id, sess := range s.sessions {
		if sess.UserID == u.ID {
			delete(s.sessions, id)
		}
	}
	return nil
}

func (s *AdminStore) SetPassword(_ context.Context, username, hash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[username]
	if !ok {
		return admin.ErrNotFound
	}
	u.PasswordHash = hash
	s.users[username] = u
	return nil
}

func (s *AdminStore) RecordLogin(_ context.Context, userID int64, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, u := range s.users {
		if u.ID == userID {
			u.LastLoginAt = at
			s.users[name] = u
		}
	}
	return nil
}

func (s *AdminStore) CreateSession(_ context.Context, sess admin.Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[sess.IDHash] = sess
	return nil
}

func (s *AdminStore) GetSession(_ context.Context, idHash string) (admin.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[idHash]
	if !ok {
		return admin.Session{}, admin.ErrNotFound
	}
	return sess, nil
}

func (s *AdminStore) DeleteSession(_ context.Context, idHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, idHash)
	return nil
}

func (s *AdminStore) DeleteUserSessions(_ context.Context, userID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sess := range s.sessions {
		if sess.UserID == userID {
			delete(s.sessions, id)
		}
	}
	return nil
}

func (s *AdminStore) DeleteExpiredSessions(_ context.Context, now time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for id, sess := range s.sessions {
		if !now.Before(sess.ExpiresAt) {
			delete(s.sessions, id)
			n++
		}
	}
	return n, nil
}

func (s *AdminStore) AddAudit(_ context.Context, e admin.AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e.ID = int64(len(s.audit) + 1)
	s.audit = append(s.audit, e)
	return nil
}

func (s *AdminStore) ListAudit(_ context.Context, beforeID int64, limit int) ([]admin.AuditEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []admin.AuditEntry
	for i := len(s.audit) - 1; i >= 0 && len(out) < limit; i-- {
		if beforeID == 0 || s.audit[i].ID < beforeID {
			out = append(out, s.audit[i])
		}
	}
	return out, nil
}
