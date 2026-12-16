// Package cache puts a Redis read-through cache in front of link storage.
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"

	"github.com/aminshahid573/url-shortener/internal/breaker"
	"github.com/aminshahid573/url-shortener/internal/shortener"
)

// notFoundMarker is cached for codes that do not exist, so repeated lookups of
// random or deleted codes do not all reach the database.
const notFoundMarker = "-"

const loadTimeout = 5 * time.Second

type Config struct {
	TTL         time.Duration
	NegativeTTL time.Duration
	KeyPrefix   string
	// Registerer, if set, receives a counter of cache lookups by result.
	Registerer prometheus.Registerer
}

// Links wraps a shortener.Repository with a Redis cache.
//
// Redis failures are logged and the call falls through to the repository, so
// an unavailable cache slows the service down but does not break it.
type Links struct {
	repo   shortener.Repository
	rdb    redis.UniversalClient
	cfg    Config
	logger *slog.Logger
	group  singleflight.Group
	now    func() time.Time

	lookups *prometheus.CounterVec
}

func NewLinks(repo shortener.Repository, rdb redis.UniversalClient, cfg Config, logger *slog.Logger) *Links {
	if cfg.TTL <= 0 {
		cfg.TTL = time.Hour
	}
	if cfg.NegativeTTL <= 0 {
		cfg.NegativeTTL = 30 * time.Second
	}
	if cfg.KeyPrefix == "" {
		cfg.KeyPrefix = "urlshort:link:"
	}
	c := &Links{repo: repo, rdb: rdb, cfg: cfg, logger: logger, now: time.Now}
	c.lookups = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "urlshort",
		Name:      "cache_lookups_total",
		Help:      "Link cache lookups by result: hit, miss or error.",
	}, []string{"result"})
	if cfg.Registerer != nil {
		cfg.Registerer.MustRegister(c.lookups)
	}
	return c
}

type cachedLink struct {
	URL       string          `json:"u"`
	CreatedAt time.Time       `json:"c"`
	ExpiresAt time.Time       `json:"e,omitzero"`
	OwnerID   string          `json:"o,omitempty"`
	Disabled  time.Time       `json:"x,omitzero"`
	Variants  []cachedVariant `json:"v,omitempty"`
}

type cachedVariant struct {
	Name   string `json:"n"`
	URL    string `json:"u"`
	Weight int    `json:"w"`
}

func (c *Links) key(code string) string {
	return c.cfg.KeyPrefix + code
}

func (c *Links) Get(ctx context.Context, code string) (shortener.Link, error) {
	if link, hit, err := c.lookup(ctx, code); hit {
		return link, err
	}

	// Collapse concurrent misses for the same code into one database query.
	// The query is detached from this caller's context because other callers
	// may be waiting on the same result.
	v, err, _ := c.group.Do(code, func() (any, error) {
		qctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loadTimeout)
		defer cancel()

		link, err := c.repo.Get(qctx, code)
		switch {
		case err == nil:
			c.store(qctx, link)
		case errors.Is(err, shortener.ErrNotFound):
			c.set(qctx, code, notFoundMarker, c.cfg.NegativeTTL)
		}
		return link, err
	})
	if err != nil {
		return shortener.Link{}, err
	}
	return v.(shortener.Link), nil
}

// lookup reads the cache. hit is false on a miss or a cache error; on a hit,
// err is ErrNotFound when the code is cached as missing.
func (c *Links) lookup(ctx context.Context, code string) (link shortener.Link, hit bool, err error) {
	raw, err := c.rdb.Get(ctx, c.key(code)).Result()
	if errors.Is(err, redis.Nil) {
		c.lookups.WithLabelValues("miss").Inc()
		return shortener.Link{}, false, nil
	}
	if err != nil {
		c.lookups.WithLabelValues("error").Inc()
		if !errors.Is(err, breaker.ErrOpen) {
			c.logger.WarnContext(ctx, "cache read failed", "err", err)
		}
		return shortener.Link{}, false, nil
	}
	c.lookups.WithLabelValues("hit").Inc()
	if raw == notFoundMarker {
		return shortener.Link{}, true, shortener.ErrNotFound
	}

	var cl cachedLink
	if err := json.Unmarshal([]byte(raw), &cl); err != nil {
		c.logger.WarnContext(ctx, "cache entry corrupt", "code", code, "err", err)
		return shortener.Link{}, false, nil
	}
	link = shortener.Link{
		Code:       code,
		URL:        cl.URL,
		CreatedAt:  cl.CreatedAt,
		ExpiresAt:  cl.ExpiresAt,
		OwnerID:    cl.OwnerID,
		DisabledAt: cl.Disabled,
	}
	for _, v := range cl.Variants {
		link.Variants = append(link.Variants, shortener.Variant(v))
	}
	return link, true, nil
}

func (c *Links) store(ctx context.Context, link shortener.Link) {
	ttl := c.cfg.TTL
	if !link.ExpiresAt.IsZero() {
		untilExpiry := link.ExpiresAt.Sub(c.now())
		if untilExpiry <= 0 {
			return
		}
		ttl = min(ttl, untilExpiry)
	}

	entry := cachedLink{
		URL:       link.URL,
		CreatedAt: link.CreatedAt,
		ExpiresAt: link.ExpiresAt,
		OwnerID:   link.OwnerID,
		Disabled:  link.DisabledAt,
	}
	for _, v := range link.Variants {
		entry.Variants = append(entry.Variants, cachedVariant(v))
	}
	body, err := json.Marshal(entry)
	if err != nil {
		c.logger.ErrorContext(ctx, "encode cache entry", "err", err)
		return
	}
	c.set(ctx, link.Code, string(body), ttl)
}

func (c *Links) set(ctx context.Context, code, value string, ttl time.Duration) {
	if err := c.rdb.Set(ctx, c.key(code), value, ttl).Err(); err != nil && !errors.Is(err, breaker.ErrOpen) {
		c.logger.WarnContext(ctx, "cache write failed", "err", err)
	}
}

func (c *Links) invalidate(ctx context.Context, code string) error {
	if err := c.rdb.Del(ctx, c.key(code)).Err(); err != nil {
		return fmt.Errorf("invalidate cache for %q: %w", code, err)
	}
	return nil
}

func (c *Links) Create(ctx context.Context, link shortener.Link) error {
	if err := c.repo.Create(ctx, link); err != nil {
		return err
	}
	// A not-found marker may be cached for this code from an earlier lookup.
	if err := c.invalidate(ctx, link.Code); err != nil {
		c.logger.WarnContext(ctx, "cache invalidation failed after create", "err", err)
	}
	return nil
}

func (c *Links) Update(ctx context.Context, code, ownerID string, u shortener.Update) (shortener.Link, error) {
	link, err := c.repo.Update(ctx, code, ownerID, u)
	if err != nil {
		return shortener.Link{}, err
	}
	// Report a failed invalidation for the same reason as in Delete.
	if err := c.invalidate(ctx, code); err != nil {
		return shortener.Link{}, err
	}
	return link, nil
}

func (c *Links) SetDisabled(ctx context.Context, code string, at time.Time) (shortener.Link, error) {
	link, err := c.repo.SetDisabled(ctx, code, at)
	if err != nil {
		return shortener.Link{}, err
	}
	// A cached copy would keep redirecting a link that was just disabled.
	if err := c.invalidate(ctx, code); err != nil {
		return shortener.Link{}, err
	}
	return link, nil
}

func (c *Links) ForceDelete(ctx context.Context, code string) error {
	if err := c.repo.ForceDelete(ctx, code); err != nil {
		return err
	}
	return c.invalidate(ctx, code)
}

// List is not cached: it serves the management API, not redirects.
func (c *Links) List(ctx context.Context, ownerID string, after shortener.Position, limit int) ([]shortener.Link, error) {
	return c.repo.List(ctx, ownerID, after, limit)
}

func (c *Links) Delete(ctx context.Context, code, ownerID string) error {
	if err := c.repo.Delete(ctx, code, ownerID); err != nil {
		return err
	}
	// A stale entry would keep redirecting a deleted link, so a failure here
	// is reported to the caller instead of being ignored.
	return c.invalidate(ctx, code)
}
