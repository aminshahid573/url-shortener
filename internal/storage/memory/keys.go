package memory

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/aminshahid573/url-shortener/internal/auth"
)

type KeyStore struct {
	mu   sync.RWMutex
	keys map[string]auth.Key
}

func NewKeyStore() *KeyStore {
	return &KeyStore{keys: make(map[string]auth.Key)}
}

func (s *KeyStore) CreateKey(_ context.Context, k auth.Key) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.keys[k.ID]; exists {
		return auth.ErrIDTaken
	}
	s.keys[k.ID] = k
	return nil
}

func (s *KeyStore) GetKey(_ context.Context, id string) (auth.Key, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	k, ok := s.keys[id]
	if !ok {
		return auth.Key{}, auth.ErrNotFound
	}
	return k, nil
}

func (s *KeyStore) ListKeys(context.Context) ([]auth.Key, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]auth.Key, 0, len(s.keys))
	for _, k := range s.keys {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b auth.Key) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out, nil
}

func (s *KeyStore) RevokeKey(_ context.Context, id string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.keys[id]
	if !ok {
		return auth.ErrNotFound
	}
	if !k.Revoked() {
		k.RevokedAt = at
		s.keys[id] = k
	}
	return nil
}
