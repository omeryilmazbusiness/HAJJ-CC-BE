package config_test

import (
	"log/slog"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
)

func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

var signingKey = strings.Repeat("s", config.MinAuthSigningKeyLength)

// required returns the smallest valid environment plus overrides.
func required(overrides map[string]string) func(string) string {
	values := map[string]string{
		"DATABASE_URL":     "postgres://api@db/hajjcc",
		"AUTH_SIGNING_KEY": signingKey,
	}
	for k, v := range overrides {
		values[k] = v
	}
	return env(values)
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := config.Load(required(nil))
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

	a := cfg.Auth
	if a.AccessTTL != 15*time.Minute || a.RefreshTTL != 24*time.Hour || a.RememberTTL != 720*time.Hour {
		t.Errorf("unexpected token lifetimes: %+v", a)
	}
	if a.MaxFailedLogins != 5 || a.LockoutDuration != 15*time.Minute {
		t.Errorf("unexpected lockout defaults: %+v", a)
	}
	if a.PasswordResetDelivery != "" || a.PreviousSigningKey != "" {
		t.Errorf("password reset and key rotation must be off by default: %+v", a)
	}
	// Closed by default: no browser origin is allowed and no proxy is
	// believed until someone says so.
	if len(cfg.CORSAllowedOrigins) != 0 || len(cfg.TrustedProxies) != 0 {
		t.Errorf("CORS origins %v and trusted proxies %v must be empty by default", cfg.CORSAllowedOrigins, cfg.TrustedProxies)
	}
	if cfg.RateLimitAuthPerMinute != 60 || cfg.RateLimitAPIPerMinute != 1200 || cfg.RateLimitPublicReportPerMinute != 120 {
		t.Errorf("unexpected rate limits: %d, %d, %d", cfg.RateLimitAuthPerMinute, cfg.RateLimitAPIPerMinute, cfg.RateLimitPublicReportPerMinute)
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := config.Load(required(map[string]string{
		"APP_ENV":               "production",
		"HTTP_ADDR":             ":9000",
		"DB_MAX_CONNS":          "25",
		"PLATFORM_API_KEY":      strings.Repeat("k", config.MinPlatformAPIKeyLength),
		"TENANT_BASE_DOMAIN":    " .Hajj360.App. ",
		"TENANT_CACHE_TTL":      "0",
		"SHUTDOWN_TIMEOUT":      "5s",
		"LOG_LEVEL":             "debug",
		"AWS_ENDPOINT_URL":      "https://t3.storageapi.dev",
		"AWS_S3_BUCKET_NAME":    "hajj-cc-media-test",
		"AWS_ACCESS_KEY_ID":     "tid_test",
		"AWS_SECRET_ACCESS_KEY": "tsec_test",
		"AWS_DEFAULT_REGION":    "auto",
		"REDIS_URL":             "redis://127.0.0.1:6379/0",
		"TURNSTILE_SECRET":      "test-turnstile-secret",
		"TURNSTILE_SITE_KEY":    "test-turnstile-site-key",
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
	if !cfg.ObjectStore.Enabled() || cfg.ObjectStore.Bucket != "hajj-cc-media-test" {
		t.Errorf("object store not loaded: %+v", cfg.ObjectStore)
	}
}

func TestLoadRequiresObjectStoreOutsideDevelopment(t *testing.T) {
	_, err := config.Load(required(map[string]string{"APP_ENV": "production"}))
	if err == nil || !strings.Contains(err.Error(), "object store") {
		t.Fatalf("got %v, want object store required", err)
	}
}

func TestLoadPORTFallback(t *testing.T) {
	cfg, err := config.Load(required(map[string]string{"PORT": "8080"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080 from PORT", cfg.HTTPAddr)
	}

	cfg, err = config.Load(required(map[string]string{"HTTP_ADDR": ":9000", "PORT": "8080"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPAddr != ":9000" {
		t.Errorf("HTTP_ADDR must win over PORT: got %q", cfg.HTTPAddr)
	}
}

func TestLoadAuthAndEdgeOverrides(t *testing.T) {
	previous := strings.Repeat("p", config.MinAuthSigningKeyLength)
	cfg, err := config.Load(required(map[string]string{
		"AUTH_SIGNING_KEY_PREVIOUS":  previous,
		"AUTH_ACCESS_TTL":            "5m",
		"AUTH_REFRESH_TTL":           "12h",
		"AUTH_REMEMBER_TTL":          "168h",
		"AUTH_MAX_FAILED_LOGINS":     "3",
		"AUTH_LOCKOUT_DURATION":      "1h",
		"PASSWORD_RESET_DELIVERY":    " LOG ",
		"CORS_ALLOWED_ORIGINS":       "https://app.hajj360.app, https://*.hajj360.app,,",
		"TRUSTED_PROXIES":            "10.0.0.0/8, 192.168.1.7, 2001:db8::/32",
		"RATE_LIMIT_AUTH_PER_MINUTE": "0",
		"RATE_LIMIT_API_PER_MINUTE":  "300",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	a := cfg.Auth
	if a.SigningKey != signingKey || a.PreviousSigningKey != previous {
		t.Error("signing keys not applied")
	}
	if a.AccessTTL != 5*time.Minute || a.RefreshTTL != 12*time.Hour || a.RememberTTL != 168*time.Hour {
		t.Errorf("token lifetimes not applied: %+v", a)
	}
	if a.MaxFailedLogins != 3 || a.LockoutDuration != time.Hour || a.PasswordResetDelivery != config.ResetDeliveryLog {
		t.Errorf("auth overrides not applied: %+v", a)
	}
	if got := strings.Join(cfg.CORSAllowedOrigins, "|"); got != "https://app.hajj360.app|https://*.hajj360.app" {
		t.Errorf("CORS origins = %q", got)
	}
	var proxies []string
	for _, p := range cfg.TrustedProxies {
		proxies = append(proxies, p.String())
	}
	if got := strings.Join(proxies, "|"); got != "10.0.0.0/8|192.168.1.7/32|2001:db8::/32" {
		t.Errorf("trusted proxies = %q", got)
	}
	if cfg.RateLimitAuthPerMinute != 0 || cfg.RateLimitAPIPerMinute != 300 {
		t.Errorf("rate limits not applied: %d, %d", cfg.RateLimitAuthPerMinute, cfg.RateLimitAPIPerMinute)
	}
}

// A reset token in a log can be redeemed by anyone who can read logs.
func TestLoadRefusesLogDeliveryOutsideDevelopment(t *testing.T) {
	for _, appEnv := range []string{"production", "staging"} {
		_, err := config.Load(required(map[string]string{"APP_ENV": appEnv, "PASSWORD_RESET_DELIVERY": "log"}))
		if err == nil || !strings.Contains(err.Error(), "PASSWORD_RESET_DELIVERY") {
			t.Errorf("APP_ENV=%s: got %v, want PASSWORD_RESET_DELIVERY to be refused", appEnv, err)
		}
	}
	if _, err := config.Load(required(map[string]string{"PASSWORD_RESET_DELIVERY": "log"})); err != nil {
		t.Errorf("development: %v", err)
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := config.Load(env(map[string]string{
		"PLATFORM_API_KEY":           "too-short",
		"DB_MAX_CONNS":               "0",
		"TENANT_CACHE_TTL":           "-1s",
		"SHUTDOWN_TIMEOUT":           "soon",
		"LOG_LEVEL":                  "chatty",
		"AUTH_SIGNING_KEY":           "weak-signing-key",
		"AUTH_SIGNING_KEY_PREVIOUS":  "weak-previous-key",
		"AUTH_ACCESS_TTL":            "0",
		"AUTH_REFRESH_TTL":           "-1h",
		"AUTH_REMEMBER_TTL":          "forever",
		"AUTH_MAX_FAILED_LOGINS":     "0",
		"AUTH_LOCKOUT_DURATION":      "long",
		"PASSWORD_RESET_DELIVERY":    "carrier-pigeon",
		"TRUSTED_PROXIES":            "10.0.0.0/8, not-an-address",
		"RATE_LIMIT_AUTH_PER_MINUTE": "-1",
		"RATE_LIMIT_API_PER_MINUTE":  "many",
	}))
	if err == nil {
		t.Fatal("invalid configuration was accepted")
	}
	for _, name := range []string{
		"DATABASE_URL", "PLATFORM_API_KEY", "DB_MAX_CONNS", "TENANT_CACHE_TTL", "SHUTDOWN_TIMEOUT", "LOG_LEVEL",
		"AUTH_SIGNING_KEY must", "AUTH_SIGNING_KEY_PREVIOUS", "AUTH_ACCESS_TTL", "AUTH_REFRESH_TTL", "AUTH_REMEMBER_TTL",
		"AUTH_MAX_FAILED_LOGINS", "AUTH_LOCKOUT_DURATION", "PASSWORD_RESET_DELIVERY", "TRUSTED_PROXIES",
		"RATE_LIMIT_AUTH_PER_MINUTE", "RATE_LIMIT_API_PER_MINUTE",
	} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not mention %s:\n%v", name, err)
		}
	}
	for _, secret := range []string{"too-short", "weak-signing-key", "weak-previous-key"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error message leaks the configured secret %q", secret)
		}
	}
}

// Without a signing key nobody could sign in, and a guessable default would
// let anybody forge a token: there is no default.
func TestLoadRequiresSigningKey(t *testing.T) {
	_, err := config.Load(env(map[string]string{"DATABASE_URL": "postgres://api@db/hajjcc"}))
	if err == nil || !strings.Contains(err.Error(), "AUTH_SIGNING_KEY is required") {
		t.Errorf("got %v, want AUTH_SIGNING_KEY to be required", err)
	}
}

func TestLoadWorkerDefaults(t *testing.T) {
	w, err := config.LoadWorker(env(map[string]string{
		"DATABASE_URL": "postgres://api@db/hajjcc",
	}))
	if err != nil {
		t.Fatalf("LoadWorker: %v", err)
	}
	if w.Env != config.EnvDevelopment || w.DBMaxConns != 4 || w.Interval != 15*time.Second {
		t.Errorf("unexpected worker defaults: %+v", w)
	}
}

func TestLoadWorkerReportsProblems(t *testing.T) {
	_, err := config.LoadWorker(env(map[string]string{
		"APP_ENV":         "production",
		"DB_MAX_CONNS":    "0",
		"WORKER_INTERVAL": "500ms",
	}))
	if err == nil {
		t.Fatal("invalid worker config was accepted")
	}
	for _, want := range []string{"DATABASE_URL", "DB_MAX_CONNS", "object store", "WORKER_INTERVAL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q:\n%v", want, err)
		}
	}
}

func TestPasswordMailNeedsAnAccountAndAnAddress(t *testing.T) {
	complete := map[string]string{
		"PASSWORD_RESET_DELIVERY": "email", "QR_PUBLIC_BASE_URL": "https://app.example.com/",
		"GMAIL_CLIENT_ID": "id", "GMAIL_CLIENT_SECRET": "secret", "GMAIL_REFRESH_TOKEN": "refresh",
	}
	cfg, err := config.Load(required(complete))
	if err != nil || cfg.AppBaseURL != "https://app.example.com" {
		t.Errorf("complete: %q, %v", cfg.AppBaseURL, err)
	}
	for _, name := range []string{"QR_PUBLIC_BASE_URL", "GMAIL_REFRESH_TOKEN"} {
		partial := maps.Clone(complete)
		delete(partial, name)
		if _, err := config.Load(required(partial)); err == nil {
			t.Errorf("accepted without %s", name)
		}
	}
	for name, value := range map[string]string{"SECRETS_KEY": "short", "APP_BASE_URL": "app.example.com"} {
		if _, err := config.Load(required(map[string]string{name: value})); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%s: %v", name, value, err)
		}
	}
	for _, name := range []string{"SSO_ALLOW_INSECURE", "GMAIL_URL"} {
		if _, err := config.Load(required(map[string]string{"APP_ENV": "production", name: "true"})); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s in production: %v", name, err)
		}
	}
}

func TestTurnstileKeysGoTogether(t *testing.T) {
	for _, only := range []string{"TURNSTILE_SECRET", "TURNSTILE_SITE_KEY"} {
		_, err := config.Load(required(map[string]string{only: "x"}))
		if err == nil || !strings.Contains(err.Error(), "TURNSTILE_SECRET and TURNSTILE_SITE_KEY must be set together") {
			t.Errorf("only %s: %v", only, err)
		}
	}
}
