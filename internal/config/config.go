// Package config loads service configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Env       string
	BaseURL   string
	HTTP      HTTP
	Log       Log
	RateLimit RateLimit
	Analytics Analytics
	Database  Database
	Redis     Redis
	// AuthEnabled requires an API key for the /api/v1 routes.
	AuthEnabled bool
	// MetricsAddr serves Prometheus metrics on a separate listener so they
	// are not exposed on the public port. Empty disables it.
	MetricsAddr string
	Tracing     Tracing
	Admin       Admin
}

type Admin struct {
	// Addr serves the admin panel on its own port, which should not be
	// reachable from the internet. Empty disables the panel.
	Addr         string
	SecureCookie bool
}

type Tracing struct {
	Enabled     bool
	SampleRatio float64
}

type HTTP struct {
	Addr              string
	ReadTimeout       time.Duration
	ReadHeaderTimeout time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	ShutdownTimeout   time.Duration
}

type RateLimit struct {
	Enabled  bool
	Requests int
	Window   time.Duration
	// TrustedProxies are networks allowed to set X-Forwarded-For.
	TrustedProxies []netip.Prefix
}

type Database struct {
	// URL is a PostgreSQL connection string. When empty, data is kept in memory.
	URL         string
	MaxConns    int
	AutoMigrate bool
	// ClickRetentionMonths is how many whole months of raw clicks are kept
	// before the current one. Zero keeps them all. Statistics are kept
	// regardless.
	ClickRetentionMonths int
}

type Redis struct {
	// URL is a redis:// or rediss:// URL. When empty, caching is disabled.
	URL         string
	CacheTTL    time.Duration
	NegativeTTL time.Duration
}

type Analytics struct {
	BufferSize    int
	BatchSize     int
	FlushInterval time.Duration
	// UniqueVisitors counts distinct visitors per link and day.
	UniqueVisitors bool
}

type Log struct {
	Level  slog.Level
	Format string
}

// Load reads the configuration from the process environment.
func Load() (Config, error) {
	return load(os.LookupEnv)
}

func load(lookup func(string) (string, bool)) (Config, error) {
	p := parser{lookup: lookup}

	env := p.string("APP_ENV", "development")
	cfg := Config{
		Env:     env,
		BaseURL: strings.TrimRight(p.string("BASE_URL", "http://localhost:8080"), "/"),
		HTTP: HTTP{
			Addr:              p.string("HTTP_ADDR", ":8080"),
			ReadTimeout:       p.duration("HTTP_READ_TIMEOUT", 5*time.Second),
			ReadHeaderTimeout: p.duration("HTTP_READ_HEADER_TIMEOUT", 2*time.Second),
			WriteTimeout:      p.duration("HTTP_WRITE_TIMEOUT", 10*time.Second),
			IdleTimeout:       p.duration("HTTP_IDLE_TIMEOUT", 60*time.Second),
			ShutdownTimeout:   p.duration("HTTP_SHUTDOWN_TIMEOUT", 15*time.Second),
		},
		Log: Log{
			Level:  p.logLevel("LOG_LEVEL", slog.LevelInfo),
			Format: strings.ToLower(p.string("LOG_FORMAT", "json")),
		},
		RateLimit: RateLimit{
			Enabled:        p.bool("RATE_LIMIT_ENABLED", true),
			Requests:       p.int("RATE_LIMIT_REQUESTS", 100),
			Window:         p.duration("RATE_LIMIT_WINDOW", time.Minute),
			TrustedProxies: p.prefixes("TRUSTED_PROXIES"),
		},
		Database: Database{
			URL:         p.string("DATABASE_URL", ""),
			MaxConns:    p.int("DATABASE_MAX_CONNS", 10),
			AutoMigrate: p.bool("DATABASE_AUTO_MIGRATE", true),

			ClickRetentionMonths: p.int("CLICK_RETENTION_MONTHS", 0),
		},
		AuthEnabled: p.bool("AUTH_ENABLED", env == "production"),
		MetricsAddr: p.optional("METRICS_ADDR", ":9090"),
		Admin: Admin{
			Addr:         p.optional("ADMIN_ADDR", ":8081"),
			SecureCookie: p.bool("ADMIN_SECURE_COOKIE", env == "production"),
		},
		Tracing: Tracing{
			// On by default whenever an OTLP endpoint is configured.
			Enabled:     p.bool("TRACING_ENABLED", p.string("OTEL_EXPORTER_OTLP_ENDPOINT", "") != "" || p.string("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "") != ""),
			SampleRatio: p.float("TRACING_SAMPLE_RATIO", 0.1),
		},
		Redis: Redis{
			URL:         p.string("REDIS_URL", ""),
			CacheTTL:    p.duration("CACHE_TTL", time.Hour),
			NegativeTTL: p.duration("CACHE_NEGATIVE_TTL", 30*time.Second),
		},
		Analytics: Analytics{
			BufferSize:     p.int("ANALYTICS_BUFFER_SIZE", 10_000),
			BatchSize:      p.int("ANALYTICS_BATCH_SIZE", 500),
			FlushInterval:  p.duration("ANALYTICS_FLUSH_INTERVAL", 2*time.Second),
			UniqueVisitors: p.bool("UNIQUE_VISITORS", true),
		},
	}

	p.check(cfg.Log.Format == "json" || cfg.Log.Format == "text", "LOG_FORMAT must be json or text")
	p.check(cfg.RateLimit.Requests > 0, "RATE_LIMIT_REQUESTS must be positive")
	p.check(cfg.Database.MaxConns > 0 && cfg.Database.MaxConns <= 1000, "DATABASE_MAX_CONNS must be between 1 and 1000")
	p.check(cfg.Database.ClickRetentionMonths >= 0 && cfg.Database.ClickRetentionMonths <= 1200, "CLICK_RETENTION_MONTHS must be between 0 and 1200")
	p.check(!cfg.IsProduction() || cfg.Database.URL != "", "DATABASE_URL is required in production")
	p.check(!cfg.AuthEnabled || cfg.Database.URL != "", "AUTH_ENABLED requires DATABASE_URL, since keys are created with keyctl")
	p.check(cfg.Tracing.SampleRatio >= 0 && cfg.Tracing.SampleRatio <= 1, "TRACING_SAMPLE_RATIO must be between 0 and 1")
	p.check(cfg.Analytics.BufferSize > 0, "ANALYTICS_BUFFER_SIZE must be positive")
	p.check(cfg.Analytics.BatchSize > 0, "ANALYTICS_BATCH_SIZE must be positive")
	p.check(validBaseURL(cfg.BaseURL), "BASE_URL must be an absolute http or https URL without query or fragment")

	if err := errors.Join(p.errs...); err != nil {
		return Config{}, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

func (c Config) IsProduction() bool {
	return c.Env == "production"
}

// BaseHost returns the host name of BaseURL without the port.
func (c Config) BaseHost() string {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func validBaseURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.RawQuery == "" && u.Fragment == ""
}

type parser struct {
	lookup func(string) (string, bool)
	errs   []error
}

func (p *parser) string(key, def string) string {
	if v, ok := p.lookup(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

// optional returns def when key is unset, and the value as given (possibly
// empty, to disable a feature) when it is set.
func (p *parser) optional(key, def string) string {
	if v, ok := p.lookup(key); ok {
		return strings.TrimSpace(v)
	}
	return def
}

func (p *parser) duration(key string, def time.Duration) time.Duration {
	raw, ok := p.lookup(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return def
	}
	d, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil {
		p.errs = append(p.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	if d <= 0 {
		p.errs = append(p.errs, fmt.Errorf("%s: must be positive", key))
		return def
	}
	return d
}

func (p *parser) int(key string, def int) int {
	raw, ok := p.lookup(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		p.errs = append(p.errs, fmt.Errorf("%s: not an integer", key))
		return def
	}
	return n
}

func (p *parser) float(key string, def float64) float64 {
	raw, ok := p.lookup(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return def
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		p.errs = append(p.errs, fmt.Errorf("%s: not a number", key))
		return def
	}
	return f
}

func (p *parser) bool(key string, def bool) bool {
	raw, ok := p.lookup(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return def
	}
	b, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		p.errs = append(p.errs, fmt.Errorf("%s: not a boolean", key))
		return def
	}
	return b
}

// prefixes parses a comma separated list of CIDRs or single IP addresses.
func (p *parser) prefixes(key string) []netip.Prefix {
	raw, ok := p.lookup(key)
	if !ok {
		return nil
	}
	var out []netip.Prefix
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			prefix, err := netip.ParsePrefix(item)
			if err != nil {
				p.errs = append(p.errs, fmt.Errorf("%s: %w", key, err))
				continue
			}
			out = append(out, prefix.Masked())
			continue
		}
		addr, err := netip.ParseAddr(item)
		if err != nil {
			p.errs = append(p.errs, fmt.Errorf("%s: %w", key, err))
			continue
		}
		out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return out
}

func (p *parser) logLevel(key string, def slog.Level) slog.Level {
	raw, ok := p.lookup(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return def
	}
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(strings.TrimSpace(raw))); err != nil {
		p.errs = append(p.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	return lvl
}

func (p *parser) check(ok bool, msg string) {
	if !ok {
		p.errs = append(p.errs, errors.New(msg))
	}
}
