package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(env(nil))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.HTTP.Addr != ":8080" {
		t.Errorf("Addr = %q, want :8080", cfg.HTTP.Addr)
	}
	if cfg.BaseURL != "http://localhost:8080" {
		t.Errorf("BaseURL = %q", cfg.BaseURL)
	}
	if cfg.Log.Level != slog.LevelInfo {
		t.Errorf("Level = %v, want info", cfg.Log.Level)
	}
	if cfg.IsProduction() {
		t.Error("default env should not be production")
	}
	if !cfg.RateLimit.Enabled || cfg.RateLimit.Requests != 100 || cfg.RateLimit.Window != time.Minute {
		t.Errorf("RateLimit = %+v", cfg.RateLimit)
	}
}

func TestLoadTrustedProxies(t *testing.T) {
	cfg, err := load(env(map[string]string{
		"TRUSTED_PROXIES": "10.0.0.0/8, 192.168.1.10 ,::1, 172.16.5.4/12",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"10.0.0.0/8", "192.168.1.10/32", "::1/128", "172.16.0.0/12"}
	if len(cfg.RateLimit.TrustedProxies) != len(want) {
		t.Fatalf("got %v", cfg.RateLimit.TrustedProxies)
	}
	for i, p := range cfg.RateLimit.TrustedProxies {
		if p.String() != want[i] {
			t.Errorf("prefix %d = %s, want %s", i, p, want[i])
		}
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := load(env(map[string]string{
		"APP_ENV":           "production",
		"DATABASE_URL":      "postgres://localhost/db",
		"BASE_URL":          "https://sho.rt/",
		"HTTP_ADDR":         ":9000",
		"HTTP_READ_TIMEOUT": "3s",
		"LOG_LEVEL":         "debug",
		"LOG_FORMAT":        "TEXT",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.BaseURL != "https://sho.rt" {
		t.Errorf("BaseURL = %q, trailing slash should be trimmed", cfg.BaseURL)
	}
	if cfg.HTTP.ReadTimeout != 3*time.Second {
		t.Errorf("ReadTimeout = %v", cfg.HTTP.ReadTimeout)
	}
	if cfg.Log.Level != slog.LevelDebug || cfg.Log.Format != "text" {
		t.Errorf("Log = %+v", cfg.Log)
	}
	if !cfg.IsProduction() {
		t.Error("expected production")
	}
}

func TestLoadCollectsAllErrors(t *testing.T) {
	_, err := load(env(map[string]string{
		"HTTP_READ_TIMEOUT":   "soon",
		"HTTP_WRITE_TIMEOUT":  "-1s",
		"LOG_LEVEL":           "loud",
		"LOG_FORMAT":          "xml",
		"BASE_URL":            "ftp://example.com",
		"RATE_LIMIT_ENABLED":  "maybe",
		"RATE_LIMIT_REQUESTS": "lots",
		"TRUSTED_PROXIES":     "10.0.0.0/33",
	}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"HTTP_READ_TIMEOUT", "HTTP_WRITE_TIMEOUT", "LOG_LEVEL", "LOG_FORMAT", "BASE_URL", "RATE_LIMIT_ENABLED", "RATE_LIMIT_REQUESTS", "TRUSTED_PROXIES"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}

func TestProductionRequiresDatabase(t *testing.T) {
	_, err := load(env(map[string]string{"APP_ENV": "production"}))
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("err = %v, want DATABASE_URL error", err)
	}
}

func TestAuthDefaults(t *testing.T) {
	cfg, err := load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AuthEnabled {
		t.Error("auth should be off by default outside production")
	}

	cfg, err = load(env(map[string]string{"APP_ENV": "production", "DATABASE_URL": "postgres://db"}))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AuthEnabled {
		t.Error("auth should be on by default in production")
	}

	if _, err := load(env(map[string]string{"AUTH_ENABLED": "true"})); err == nil {
		t.Error("auth without a database should be rejected")
	}
}

func TestMetricsAddrCanBeDisabled(t *testing.T) {
	cfg, err := load(env(nil))
	if err != nil || cfg.MetricsAddr != ":9090" {
		t.Fatalf("default MetricsAddr = %q, %v", cfg.MetricsAddr, err)
	}
	cfg, err = load(env(map[string]string{"METRICS_ADDR": ""}))
	if err != nil || cfg.MetricsAddr != "" {
		t.Fatalf("MetricsAddr = %q, %v, want empty", cfg.MetricsAddr, err)
	}
}

func TestTracingConfig(t *testing.T) {
	cfg, err := load(env(nil))
	if err != nil || cfg.Tracing.Enabled || cfg.Tracing.SampleRatio != 0.1 {
		t.Fatalf("defaults = %+v, %v", cfg.Tracing, err)
	}
	cfg, err = load(env(map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://collector:4318"}))
	if err != nil || !cfg.Tracing.Enabled {
		t.Fatalf("an OTLP endpoint should enable tracing: %+v, %v", cfg.Tracing, err)
	}
	cfg, err = load(env(map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://collector:4318", "TRACING_ENABLED": "false"}))
	if err != nil || cfg.Tracing.Enabled {
		t.Fatalf("TRACING_ENABLED=false should win: %+v, %v", cfg.Tracing, err)
	}
	for _, bad := range []string{"1.5", "-0.1", "half"} {
		if _, err := load(env(map[string]string{"TRACING_SAMPLE_RATIO": bad})); err == nil {
			t.Errorf("TRACING_SAMPLE_RATIO=%s should be rejected", bad)
		}
	}
}
