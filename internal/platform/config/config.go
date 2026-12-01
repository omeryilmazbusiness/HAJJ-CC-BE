// Package config loads process configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

const (
	// MinPlatformAPIKeyLength is the shortest accepted control-plane key.
	MinPlatformAPIKeyLength = 32
	// MinAuthSigningKeyLength is the shortest accepted access-token signing
	// key: 256 bits, the size of the HMAC-SHA256 output.
	MinAuthSigningKeyLength = 32

	EnvDevelopment = "development"

	// ResetDeliveryLog writes password reset tokens to the log. It is for
	// development only.
	ResetDeliveryLog = "log"
)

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

	Auth Auth

	// CORSAllowedOrigins lists the browser origins that may call the API,
	// exactly or as "https://*.example.com". Empty allows none.
	CORSAllowedOrigins []string
	// TrustedProxies are the networks whose X-Forwarded-For header is
	// believed. Empty means the API is reached directly.
	TrustedProxies []netip.Prefix
	// Rate limits are per client address and minute; zero disables one.
	RateLimitAuthPerMinute int
	RateLimitAPIPerMinute  int

	LogLevel        slog.Level
	ShutdownTimeout time.Duration
}

// Auth configures sign-in and sessions.
type Auth struct {
	// SigningKey signs access tokens. PreviousSigningKey is still accepted
	// for verification, so that a key can be rotated without signing every
	// user out.
	SigningKey         string
	PreviousSigningKey string

	AccessTTL time.Duration
	// RefreshTTL is how long a session lasts; RememberTTL applies instead
	// when the user asked for the device to be remembered.
	RefreshTTL  time.Duration
	RememberTTL time.Duration

	MaxFailedLogins int
	LockoutDuration time.Duration

	// PasswordResetDelivery selects how reset tokens reach users. Empty
	// turns self-service reset off.
	PasswordResetDelivery string
}

// Load reads configuration through getenv (os.Getenv in production) and
// reports every problem at once.
func Load(getenv func(string) string) (Config, error) {
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	cfg := Config{
		Env:              orDefault(getenv("APP_ENV"), EnvDevelopment),
		HTTPAddr:         orDefault(getenv("HTTP_ADDR"), listenAddr(getenv("PORT"), ":8090")),
		DatabaseURL:      getenv("DATABASE_URL"),
		PlatformAPIKey:   getenv("PLATFORM_API_KEY"),
		TenantBaseDomain: strings.ToLower(strings.Trim(strings.TrimSpace(getenv("TENANT_BASE_DOMAIN")), ".")),
		Auth: Auth{
			SigningKey:            getenv("AUTH_SIGNING_KEY"),
			PreviousSigningKey:    getenv("AUTH_SIGNING_KEY_PREVIOUS"),
			PasswordResetDelivery: strings.ToLower(strings.TrimSpace(getenv("PASSWORD_RESET_DELIVERY"))),
		},
		CORSAllowedOrigins: splitList(getenv("CORS_ALLOWED_ORIGINS")),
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

	// --- authentication ---
	a := &cfg.Auth
	switch {
	case a.SigningKey == "":
		fail("AUTH_SIGNING_KEY is required")
	case len(a.SigningKey) < MinAuthSigningKeyLength:
		fail("AUTH_SIGNING_KEY must be at least %d characters", MinAuthSigningKeyLength)
	}
	if k := a.PreviousSigningKey; k != "" && len(k) < MinAuthSigningKeyLength {
		fail("AUTH_SIGNING_KEY_PREVIOUS must be at least %d characters", MinAuthSigningKeyLength)
	}
	positive := func(name string, def time.Duration) time.Duration {
		d, err := parseDuration(getenv(name), def)
		if err != nil || d <= 0 {
			fail("%s must be a positive duration such as %s", name, def)
		}
		return d
	}
	a.AccessTTL = positive("AUTH_ACCESS_TTL", 15*time.Minute)
	a.RefreshTTL = positive("AUTH_REFRESH_TTL", 24*time.Hour)
	a.RememberTTL = positive("AUTH_REMEMBER_TTL", 30*24*time.Hour)
	a.LockoutDuration = positive("AUTH_LOCKOUT_DURATION", 15*time.Minute)
	if a.MaxFailedLogins, err = parseInt(getenv("AUTH_MAX_FAILED_LOGINS"), 5); err != nil || a.MaxFailedLogins < 1 {
		fail("AUTH_MAX_FAILED_LOGINS must be a positive integer")
	}
	switch a.PasswordResetDelivery {
	case "":
	case ResetDeliveryLog:
		// A reset token in a log can be redeemed by anyone who reads logs.
		if cfg.Env != EnvDevelopment {
			fail("PASSWORD_RESET_DELIVERY=%s is only allowed when APP_ENV=%s", ResetDeliveryLog, EnvDevelopment)
		}
	default:
		fail("PASSWORD_RESET_DELIVERY must be empty or %q", ResetDeliveryLog)
	}

	// --- edge ---
	for _, raw := range splitList(getenv("TRUSTED_PROXIES")) {
		prefix, err := parsePrefix(raw)
		if err != nil {
			fail("TRUSTED_PROXIES must list IP addresses or CIDR networks, got %q", raw)
			continue
		}
		cfg.TrustedProxies = append(cfg.TrustedProxies, prefix)
	}
	if cfg.RateLimitAuthPerMinute, err = parseInt(getenv("RATE_LIMIT_AUTH_PER_MINUTE"), 60); err != nil || cfg.RateLimitAuthPerMinute < 0 {
		fail("RATE_LIMIT_AUTH_PER_MINUTE must be a non-negative integer")
	}
	if cfg.RateLimitAPIPerMinute, err = parseInt(getenv("RATE_LIMIT_API_PER_MINUTE"), 1200); err != nil || cfg.RateLimitAPIPerMinute < 0 {
		fail("RATE_LIMIT_API_PER_MINUTE must be a non-negative integer")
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

// listenAddr turns a bare PORT (as set by Railway and similar hosts) into a
// bind address. HTTP_ADDR always wins when set.
func listenAddr(port, fallback string) string {
	port = strings.TrimSpace(port)
	if port == "" {
		return fallback
	}
	if strings.Contains(port, ":") {
		return port
	}
	return ":" + port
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

// splitList reads a comma-separated value, dropping empty items.
func splitList(v string) []string {
	var items []string
	for item := range strings.SplitSeq(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// parsePrefix accepts a network ("10.0.0.0/8") or a single address.
func parsePrefix(v string) (netip.Prefix, error) {
	if strings.Contains(v, "/") {
		prefix, err := netip.ParsePrefix(v)
		return prefix.Masked(), err
	}
	addr, err := netip.ParseAddr(v)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}
