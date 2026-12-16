// Package memory provides in-memory storage, used for local development and tests.
package memory

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/aminshahid573/url-shortener/internal/shortener"
)

type LinkStore struct {
	mu    sync.RWMutex
	links map[string]shortener.Link
}

func NewLinkStore() *LinkStore {
	return &LinkStore{links: make(map[string]shortener.Link)}
}

func (s *LinkStore) Create(_ context.Context, link shortener.Link) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.links[link.Code]; exists {
		return shortener.ErrCodeTaken
	}
	s.links[link.Code] = clone(link)
	return nil
}

// clone copies a link so that callers never share its variants slice with
// the store.
func clone(l shortener.Link) shortener.Link {
	l.Variants = slices.Clone(l.Variants)
	return l
}

func (s *LinkStore) Get(_ context.Context, code string) (shortener.Link, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	link, ok := s.links[code]
	if !ok {
		return shortener.Link{}, shortener.ErrNotFound
	}
	return clone(link), nil
}

func (s *LinkStore) Delete(_ context.Context, code, ownerID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if link, ok := s.links[code]; !ok || link.OwnerID != ownerID {
		return shortener.ErrNotFound
	}
	delete(s.links, code)
	return nil
}

func (s *LinkStore) Update(_ context.Context, code, ownerID string, u shortener.Update) (shortener.Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	link, ok := s.links[code]
	if !ok || link.OwnerID != ownerID {
		return shortener.Link{}, shortener.ErrNotFound
	}
	switch {
	case u.URL != nil:
		link.URL = *u.URL
		link.Variants = nil
	case u.Variants != nil && len(*u.Variants) > 0:
		link.URL = (*u.Variants)[0].URL
		link.Variants = slices.Clone(*u.Variants)
	case u.Variants != nil:
		link.Variants = nil
	}
	switch {
	case u.ClearExpiry:
		link.ExpiresAt = time.Time{}
	case u.ExpiresAt != nil:
		link.ExpiresAt = *u.ExpiresAt
	}
	s.links[code] = link
	return clone(link), nil
}

func (s *LinkStore) SetDisabled(_ context.Context, code string, at time.Time) (shortener.Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	link, ok := s.links[code]
	if !ok {
		return shortener.Link{}, shortener.ErrNotFound
	}
	link.DisabledAt = at
	s.links[code] = link
	return clone(link), nil
}

func (s *LinkStore) ForceDelete(_ context.Context, code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.links[code]; !ok {
		return shortener.ErrNotFound
	}
	delete(s.links, code)
	return nil
}

func (s *LinkStore) List(_ context.Context, ownerID string, after shortener.Position, limit int) ([]shortener.Link, error) {
	s.mu.RLock()
	var out []shortener.Link
	for _, l := range s.links {
		if l.OwnerID == ownerID && after.Before(l) {
			out = append(out, clone(l))
		}
	}
	s.mu.RUnlock()

	slices.SortFunc(out, func(a, b shortener.Link) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(b.Code, a.Code)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
