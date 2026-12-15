// Package auth issues and verifies API keys.
//
// A key looks like usk_<id><secret>, where id is 8 and secret is 32 base62
// characters. Only a SHA-256 hash of the full key is stored. Keys carry about
// 190 bits of randomness, so a fast hash is enough; a slow password hash would
// only add latency to every request.
package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aminshahid573/url-shortener/internal/randx"
)

const (
	tokenPrefix = "usk_"
	idLength    = 8
	secretLen   = 32
	tokenLength = len(tokenPrefix) + idLength + secretLen
)

var (
	ErrInvalidKey = errors.New("invalid api key")
	ErrNotFound   = errors.New("api key not found")
	ErrIDTaken    = errors.New("api key id already exists")
)

type Key struct {
	ID         string
	Name       string
	SecretHash []byte
	CreatedAt  time.Time
	RevokedAt  time.Time
}

func (k Key) Revoked() bool {
	return !k.RevokedAt.IsZero()
}

// Store persists API keys. Create returns ErrIDTaken for a duplicate ID, and
// Get and Revoke return ErrNotFound for unknown IDs.
type Store interface {
	CreateKey(ctx context.Context, k Key) error
	GetKey(ctx context.Context, id string) (Key, error)
	ListKeys(ctx context.Context) ([]Key, error)
	RevokeKey(ctx context.Context, id string, at time.Time) error
}

type Service struct {
	store Store
	now   func() time.Time
}

func NewService(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

// Issue creates a key and returns the plaintext token. The token cannot be
// recovered later, so it must be shown to the user right away.
func (s *Service) Issue(ctx context.Context, name string) (string, Key, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return "", Key{}, errors.New("name must be between 1 and 100 characters")
	}

	for range 3 {
		id, err := randx.String(idLength)
		if err != nil {
			return "", Key{}, err
		}
		secret, err := randx.String(secretLen)
		if err != nil {
			return "", Key{}, err
		}
		token := tokenPrefix + id + secret

		k := Key{
			ID:         id,
			Name:       name,
			SecretHash: hash(token),
			CreatedAt:  s.now().UTC().Truncate(time.Microsecond),
		}
		err = s.store.CreateKey(ctx, k)
		if errors.Is(err, ErrIDTaken) {
			continue
		}
		if err != nil {
			return "", Key{}, fmt.Errorf("store api key: %w", err)
		}
		return token, k, nil
	}
	return "", Key{}, fmt.Errorf("generate unique key id: %w", ErrIDTaken)
}

// Authenticate returns the key for a token, or ErrInvalidKey if the token is
// malformed, unknown, revoked or does not match.
func (s *Service) Authenticate(ctx context.Context, token string) (Key, error) {
	if len(token) != tokenLength || !strings.HasPrefix(token, tokenPrefix) {
		return Key{}, ErrInvalidKey
	}
	id := token[len(tokenPrefix) : len(tokenPrefix)+idLength]

	k, err := s.store.GetKey(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return Key{}, ErrInvalidKey
	}
	if err != nil {
		return Key{}, fmt.Errorf("load api key: %w", err)
	}
	if subtle.ConstantTimeCompare(hash(token), k.SecretHash) != 1 || k.Revoked() {
		return Key{}, ErrInvalidKey
	}
	return k, nil
}

func (s *Service) List(ctx context.Context) ([]Key, error) {
	return s.store.ListKeys(ctx)
}

func (s *Service) Revoke(ctx context.Context, id string) error {
	return s.store.RevokeKey(ctx, id, s.now().UTC())
}

func hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

type ctxKey struct{}

func WithKey(ctx context.Context, k Key) context.Context {
	return context.WithValue(ctx, ctxKey{}, k)
}

// FromContext returns the authenticated key, if any.
func FromContext(ctx context.Context) (Key, bool) {
	k, ok := ctx.Value(ctxKey{}).(Key)
	return k, ok
}
