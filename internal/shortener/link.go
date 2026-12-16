// Package shortener contains the core link shortening logic.
package shortener

import (
	"errors"
	"fmt"
	"time"
)

type Link struct {
	Code      string
	URL       string
	CreatedAt time.Time
	// ExpiresAt is zero when the link never expires.
	ExpiresAt time.Time
	// OwnerID is the API key that created the link, or empty when
	// authentication is disabled.
	OwnerID string
	// DisabledAt is set when an administrator has taken the link down, for
	// example for abuse. Disabled links do not redirect.
	DisabledAt time.Time
	// Variants makes this a split link that sends each visitor to one of
	// several destinations. URL is then the first variant's URL. Empty for
	// an ordinary link.
	Variants []Variant
}

func (l Link) Disabled() bool {
	return !l.DisabledAt.IsZero()
}

func (l Link) Expired(now time.Time) bool {
	return !l.ExpiresAt.IsZero() && !now.Before(l.ExpiresAt)
}

var (
	ErrNotFound  = errors.New("link not found")
	ErrCodeTaken = errors.New("short code already in use")
	ErrExpired   = errors.New("link has expired")
	ErrDisabled  = errors.New("link has been disabled")
)

// ValidationError describes invalid input for a single field.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

func invalid(field, msg string) error {
	return &ValidationError{Field: field, Message: msg}
}
