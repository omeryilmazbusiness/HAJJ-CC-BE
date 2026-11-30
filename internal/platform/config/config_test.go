package config_test

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
)

func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := config.Load(env(map[string]string{"DATABASE_URL": "postgres://api@db/hajjcc"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Env != "development" || cfg.HTTPAddr != ":8090" || cfg.DBMaxConns != 10 {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
	if cfg.TenantCacheTTL != 30*time.Second || cfg.ShutdownTimeout != 20*time.Second || cfg.LogLevel != slog.LevelInfo {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
	if cfg.PlatformAPIKey != "" || cfg.TenantBaseDomain != "" {
		t.Errorf("optional features must be off by default: %+v", cfg)
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := config.Load(env(map[string]string{
		"DATABASE_URL":       "postgres://api@db/hajjcc",
		"APP_ENV":            "production",
		"HTTP_ADDR":          ":9000",
		"DB_MAX_CONNS":       "25",
		"PLATFORM_API_KEY":   strings.Repeat("k", config.MinPlatformAPIKeyLength),
		"TENANT_BASE_DOMAIN": " .Hajj360.App. ",
		"TENANT_CACHE_TTL":   "0",
		"SHUTDOWN_TIMEOUT":   "5s",
		"LOG_LEVEL":          "debug",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Env != "production" || cfg.HTTPAddr != ":9000" || cfg.DBMaxConns != 25 || cfg.LogLevel != slog.LevelDebug {
		t.Errorf("overrides not applied: %+v", cfg)
	}
	if cfg.TenantBaseDomain != "hajj360.app" {
		t.Errorf("base domain = %q, want it normalised to hajj360.app", cfg.TenantBaseDomain)
	}
	if cfg.TenantCacheTTL != 0 || cfg.ShutdownTimeout != 5*time.Second {
		t.Errorf("durations not applied: %+v", cfg)
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := config.Load(env(map[string]string{
		"PLATFORM_API_KEY": "too-short",
		"DB_MAX_CONNS":     "0",
		"TENANT_CACHE_TTL": "-1s",
		"SHUTDOWN_TIMEOUT": "soon",
		"LOG_LEVEL":        "chatty",
	}))
	if err == nil {
		t.Fatal("invalid configuration was accepted")
	}
	for _, name := range []string{"DATABASE_URL", "PLATFORM_API_KEY", "DB_MAX_CONNS", "TENANT_CACHE_TTL", "SHUTDOWN_TIMEOUT", "LOG_LEVEL"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not mention %s:\n%v", name, err)
		}
	}
	if strings.Contains(err.Error(), "too-short") {
		t.Error("the error message leaks the configured platform key")
	}
}
