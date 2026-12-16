package shortener

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

const (
	DefaultPageSize = 20
	MaxPageSize     = 100
)

// Position is a point in an owner's link list, ordered by creation time and
// then code, newest first. The zero Position means the start of the list.
type Position struct {
	CreatedAt time.Time
	Code      string
}

func (p Position) IsZero() bool {
	return p.CreatedAt.IsZero() && p.Code == ""
}

// Before reports whether a link sorts after p in the newest-first order.
func (p Position) Before(l Link) bool {
	if p.IsZero() {
		return true
	}
	if !l.CreatedAt.Equal(p.CreatedAt) {
		return l.CreatedAt.Before(p.CreatedAt)
	}
	return l.Code < p.Code
}

var ErrInvalidCursor = errors.New("invalid cursor")

type cursorBody struct {
	T time.Time `json:"t"`
	C string    `json:"c"`
}

// EncodeCursor turns a position into an opaque string for API clients.
func EncodeCursor(p Position) string {
	b, _ := json.Marshal(cursorBody{T: p.CreatedAt.UTC(), C: p.Code})
	return base64.RawURLEncoding.EncodeToString(b)
}

func DecodeCursor(s string) (Position, error) {
	if s == "" {
		return Position{}, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return Position{}, ErrInvalidCursor
	}
	var c cursorBody
	if err := json.Unmarshal(raw, &c); err != nil || c.T.IsZero() || !ValidCode(c.C) {
		return Position{}, ErrInvalidCursor
	}
	return Position{CreatedAt: c.T, Code: c.C}, nil
}

type Page struct {
	Links []Link
	// Next is the cursor for the following page, or empty on the last page.
	Next string
}

// List returns one page of an owner's links, newest first. Keyset pagination
// keeps every page equally cheap and stable while links are added or removed.
func (s *Service) List(ctx context.Context, ownerID, cursor string, limit int) (Page, error) {
	after, err := DecodeCursor(cursor)
	if err != nil {
		return Page{}, err
	}
	if limit <= 0 {
		limit = DefaultPageSize
	}
	limit = min(limit, MaxPageSize)

	// Fetch one extra row to learn whether another page exists.
	links, err := s.repo.List(ctx, ownerID, after, limit+1)
	if err != nil {
		return Page{}, err
	}

	page := Page{Links: links}
	if len(links) > limit {
		page.Links = links[:limit]
		last := page.Links[limit-1]
		page.Next = EncodeCursor(Position{CreatedAt: last.CreatedAt, Code: last.Code})
	}
	return page, nil
}

// Update describes changes to a link. Nil fields are left as they are.
type Update struct {
	// URL sends all traffic to one destination, which also turns a split
	// link back into an ordinary one.
	URL *string
	// Variants replaces a link's variants, making it a split link, and sets
	// URL to the first one. An empty list turns a split link back into an
	// ordinary one that keeps its current URL.
	Variants *[]Variant
	// ExpiresAt sets a new expiry. Use ClearExpiry to remove it instead.
	ExpiresAt   *time.Time
	ClearExpiry bool
}

func (u Update) empty() bool {
	return u.URL == nil && u.Variants == nil && u.ExpiresAt == nil && !u.ClearExpiry
}

func (s *Service) Update(ctx context.Context, ownerID, code string, u Update) (Link, error) {
	if !ValidCode(code) {
		return Link{}, ErrNotFound
	}
	if u.empty() {
		return Link{}, invalid("body", "nothing to update")
	}
	if u.ExpiresAt != nil && u.ClearExpiry {
		return Link{}, invalid("expires_at", "cannot both set and clear the expiry")
	}

	if u.URL != nil && u.Variants != nil {
		return Link{}, invalid("url", "set either url or variants, not both")
	}

	if u.URL != nil {
		dest, err := normalizeURL(*u.URL, s.blockedHosts)
		if err != nil {
			return Link{}, err
		}
		u.URL = &dest
	}
	if u.Variants != nil && len(*u.Variants) > 0 {
		variants, err := normalizeVariants(*u.Variants, s.blockedHosts)
		if err != nil {
			return Link{}, err
		}
		u.Variants = &variants
	}
	if u.ExpiresAt != nil {
		exp := u.ExpiresAt.UTC().Truncate(time.Microsecond)
		if !exp.After(s.now()) {
			return Link{}, invalid("expires_at", "must be in the future")
		}
		u.ExpiresAt = &exp
	}
	return s.repo.Update(ctx, code, ownerID, u)
}
