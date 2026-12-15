// Package memory provides in-memory storage, used for local development and tests.
package memory

import (
	"context"
	"sync"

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
	s.links[link.Code] = link
	return nil
}

func (s *LinkStore) Get(_ context.Context, code string) (shortener.Link, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	link, ok := s.links[code]
	if !ok {
		return shortener.Link{}, shortener.ErrNotFound
	}
	return link, nil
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
