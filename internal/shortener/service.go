package shortener

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Repository persists links.
//
// Create returns ErrCodeTaken when the code already exists, and Get returns
// ErrNotFound for unknown codes. Update and Delete only touch a link that
// belongs to ownerID and return ErrNotFound otherwise. List returns an
// owner's links newest first, starting after the given position.
type Repository interface {
	Create(ctx context.Context, link Link) error
	Get(ctx context.Context, code string) (Link, error)
	Update(ctx context.Context, code, ownerID string, u Update) (Link, error)
	Delete(ctx context.Context, code, ownerID string) error
	List(ctx context.Context, ownerID string, after Position, limit int) ([]Link, error)

	// SetDisabled and ForceDelete are administrator operations and ignore
	// ownership. Both return ErrNotFound for unknown codes.
	SetDisabled(ctx context.Context, code string, disabledAt time.Time) (Link, error)
	ForceDelete(ctx context.Context, code string) error
}

// CreateParams describes a new link. Set either URL or Variants.
type CreateParams struct {
	URL       string
	Variants  []Variant
	Alias     string
	ExpiresAt time.Time
	OwnerID   string
}

type Service struct {
	repo         Repository
	codes        CodeGenerator
	now          func() time.Time
	blockedHosts map[string]struct{}
	maxAttempts  int
}

type Option func(*Service)

// WithClock overrides the time source, mainly for tests.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// WithCodeGenerator replaces the default random code generator.
func WithCodeGenerator(g CodeGenerator) Option {
	return func(s *Service) { s.codes = g }
}

// WithBlockedHosts prevents links to the given hosts, typically the service's own host.
func WithBlockedHosts(hosts ...string) Option {
	return func(s *Service) {
		for _, h := range hosts {
			s.blockedHosts[strings.ToLower(h)] = struct{}{}
		}
	}
}

const defaultCodeLength = 7

func NewService(repo Repository, opts ...Option) *Service {
	s := &Service{
		repo:         repo,
		codes:        RandomCode{Length: defaultCodeLength},
		now:          time.Now,
		blockedHosts: make(map[string]struct{}),
		maxAttempts:  5,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *Service) Create(ctx context.Context, p CreateParams) (Link, error) {
	var variants []Variant
	if len(p.Variants) > 0 {
		if strings.TrimSpace(p.URL) != "" {
			return Link{}, invalid("url", "set either url or variants, not both")
		}
		var err error
		if variants, err = normalizeVariants(p.Variants, s.blockedHosts); err != nil {
			return Link{}, err
		}
		p.URL = variants[0].URL
	}

	dest, err := normalizeURL(p.URL, s.blockedHosts)
	if err != nil {
		return Link{}, err
	}

	// Postgres keeps microseconds, so truncate here to return the same
	// timestamps that a later read would.
	now := s.now().UTC().Truncate(time.Microsecond)
	if !p.ExpiresAt.IsZero() && !p.ExpiresAt.After(now) {
		return Link{}, invalid("expires_at", "must be in the future")
	}

	link := Link{
		URL:       dest,
		CreatedAt: now,
		ExpiresAt: p.ExpiresAt.UTC().Truncate(time.Microsecond),
		OwnerID:   p.OwnerID,
		Variants:  variants,
	}

	if p.Alias != "" {
		if err := validateAlias(p.Alias); err != nil {
			return Link{}, err
		}
		link.Code = p.Alias
		if err := s.repo.Create(ctx, link); err != nil {
			return Link{}, err
		}
		return link, nil
	}

	for range s.maxAttempts {
		code, err := s.codes.Generate()
		if err != nil {
			return Link{}, err
		}
		link.Code = code
		err = s.repo.Create(ctx, link)
		if err == nil {
			return link, nil
		}
		if !errors.Is(err, ErrCodeTaken) {
			return Link{}, err
		}
	}
	return Link{}, fmt.Errorf("generate unique code after %d attempts: %w", s.maxAttempts, ErrCodeTaken)
}

// Get returns a link regardless of whether it has expired.
func (s *Service) Get(ctx context.Context, code string) (Link, error) {
	if !ValidCode(code) {
		return Link{}, ErrNotFound
	}
	return s.repo.Get(ctx, code)
}

// GetOwned returns a link only if it belongs to ownerID. Links owned by
// someone else are reported as not found so their existence is not revealed.
func (s *Service) GetOwned(ctx context.Context, ownerID, code string) (Link, error) {
	link, err := s.Get(ctx, code)
	if err != nil {
		return Link{}, err
	}
	if link.OwnerID != ownerID {
		return Link{}, ErrNotFound
	}
	return link, nil
}

// Resolve returns the link for a redirect. Expired links yield ErrExpired.
func (s *Service) Resolve(ctx context.Context, code string) (Link, error) {
	link, err := s.Get(ctx, code)
	if err != nil {
		return Link{}, err
	}
	if link.Disabled() {
		return Link{}, ErrDisabled
	}
	if link.Expired(s.now()) {
		return Link{}, ErrExpired
	}
	return link, nil
}

// Disable takes a link down, or puts it back when disabled is false. It is
// meant for administrators and ignores ownership.
func (s *Service) Disable(ctx context.Context, code string, disabled bool) (Link, error) {
	if !ValidCode(code) {
		return Link{}, ErrNotFound
	}
	var at time.Time
	if disabled {
		at = s.now().UTC().Truncate(time.Microsecond)
	}
	return s.repo.SetDisabled(ctx, code, at)
}

// ForceDelete deletes a link whoever owns it. It is meant for administrators.
func (s *Service) ForceDelete(ctx context.Context, code string) error {
	if !ValidCode(code) {
		return ErrNotFound
	}
	return s.repo.ForceDelete(ctx, code)
}

func (s *Service) Delete(ctx context.Context, ownerID, code string) error {
	if !ValidCode(code) {
		return ErrNotFound
	}
	return s.repo.Delete(ctx, code, ownerID)
}
