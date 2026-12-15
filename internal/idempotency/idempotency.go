// Package idempotency stores the outcome of requests sent with an
// Idempotency-Key header, so a retried request gets the original response
// instead of running twice.
package idempotency

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"
)

type State string

const (
	StateInProgress State = "in_progress"
	StateDone       State = "done"
)

// Record is what is kept for one key.
type Record struct {
	State State `json:"state"`
	// Fingerprint identifies the request body, so a key reused for a
	// different request can be detected.
	Fingerprint string `json:"fp"`
	Status      int    `json:"status,omitempty"`
	ContentType string `json:"ct,omitempty"`
	Location    string `json:"loc,omitempty"`
	Body        []byte `json:"body,omitempty"`
}

var ErrNotStarted = errors.New("idempotency key was not claimed")

// Store keeps records by scope. Implementations must make Begin atomic: of
// several concurrent callers with the same scope, exactly one gets claimed.
type Store interface {
	// Begin claims scope for a new request. If the scope is already taken,
	// it returns the existing record and claimed is false.
	Begin(ctx context.Context, scope, fingerprint string, lockTTL time.Duration) (existing Record, claimed bool, err error)
	// Complete stores the final response for a claimed scope.
	Complete(ctx context.Context, scope string, rec Record, ttl time.Duration) error
	// Release drops a claim so the request can be retried, for example after a server error.
	Release(ctx context.Context, scope string) error
}

// Scope builds the storage key for a request. Keys are namespaced by the
// caller, so two API keys can use the same Idempotency-Key independently.
func Scope(owner, method, path, key string) string {
	sum := sha256.Sum256([]byte(owner + "\x00" + method + "\x00" + path + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

func Fingerprint(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}
