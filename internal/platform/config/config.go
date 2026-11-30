// Package config loads process configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// MinPlatformAPIKeyLength is the shortest accepted control-plane key.
const MinPlatformAPIKeyLength = 32

type Config struct {
	Env      string
	HTTPAddr string

	// DatabaseURL must point at a restricted role: the API refuses to start
	// with a role that bypasses row-level security.
	DatabaseURL string
	DBMaxConns  int32

	// PlatformAPIKey protects the control-plane API. When empty the
	// control-plane routes are not mounted at all.
	PlatformAPIKey string

	// TenantBaseDomain enables subdomain tenant resolution:
	// "{slug}.{TenantBaseDomain}". Empty disables it.
	TenantBaseDomain string
	// TenantCacheTTL bounds how long a tenant status change can take to reach
	// other API instances. Zero disables the cache.
	TenantCacheTTL time.Duration

	LogLevel        slog.Level
	ShutdownTimeout time.Duration
}

// Load reads configuration through getenv (os.Getenv in production) and
// reports every problem at once.
func Load(getenv func(string) string) (Config, error) {
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	cfg := Config{
		Env:              orDefault(getenv("APP_ENV"), "development"),
		HTTPAddr:         orDefault(getenv("HTTP_ADDR"), ":8090"),
		DatabaseURL:      getenv("DATABASE_URL"),
		PlatformAPIKey:   getenv("PLATFORM_API_KEY"),
		TenantBaseDomain: strings.ToLower(strings.Trim(strings.TrimSpace(getenv("TENANT_BASE_DOMAIN")), ".")),
	}

	if cfg.DatabaseURL == "" {
		fail("DATABASE_URL is required")
	}
	if k := cfg.PlatformAPIKey; k != "" && len(k) < MinPlatformAPIKeyLength {
		fail("PLATFORM_API_KEY must be at least %d characters", MinPlatformAPIKeyLength)
	}

	maxConns, err := parseInt(getenv("DB_MAX_CONNS"), 10)
	if err != nil || maxConns < 1 {
		fail("DB_MAX_CONNS must be a positive integer")
	}
	cfg.DBMaxConns = int32(maxConns)

	if cfg.TenantCacheTTL, err = parseDuration(getenv("TENANT_CACHE_TTL"), 30*time.Second); err != nil || cfg.TenantCacheTTL < 0 {
		fail("TENANT_CACHE_TTL must be a non-negative duration such as 30s")
	}
	if cfg.ShutdownTimeout, err = parseDuration(getenv("SHUTDOWN_TIMEOUT"), 20*time.Second); err != nil || cfg.ShutdownTimeout <= 0 {
		fail("SHUTDOWN_TIMEOUT must be a positive duration such as 20s")
	}
	if err := cfg.LogLevel.UnmarshalText([]byte(orDefault(getenv("LOG_LEVEL"), "info"))); err != nil {
		fail("LOG_LEVEL must be one of debug, info, warn, error")
	}

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration: %w", errors.Join(errs...))
	}
	return cfg, nil
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func parseInt(v string, def int) (int, error) {
	if v == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 32)
	return int(n), err
}

func parseDuration(v string, def time.Duration) (time.Duration, error) {
	if v == "" {
		return def, nil
	}
	return time.ParseDuration(v)
}
