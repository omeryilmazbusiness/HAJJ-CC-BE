// Package config loads process configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"net/netip"
	"net/url"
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
	// MinSecretsKeyLength is the shortest accepted key for stored secrets.
	MinSecretsKeyLength = 32

	EnvDevelopment = "development"

	// ResetDeliveryLog writes password reset tokens to the log. It is for
	// development only.
	ResetDeliveryLog = "log"
	// ResetDeliveryEmail mails a link from the Google account that sends the
	// support messages.
	ResetDeliveryEmail = "email"
)

type Config struct {
	Env string
	// APIDocsEnabled serves /docs and /openapi.yaml. API_DOCS_ENABLED=true or
	// false decides; unset means on in development and off elsewhere.
	APIDocsEnabled bool
	HTTPAddr       string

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

	// ObjectStore is the private S3-compatible bucket (Railway Buckets).
	// Empty Bucket disables media uploads; production refuses to start
	// without it so evidence never lands as client-invented keys only.
	ObjectStore ObjectStore

	// QRPublicBaseURL is encoded into QR images as {base}/q/{token}.
	// Empty encodes the bare token (API-only scanners).
	QRPublicBaseURL string

	// RedisURL backs one-time QR sessions and shared public rate limits.
	// Empty uses an in-process store (single node / tests only).
	RedisURL string
	// PublicSessionTTL is the one-time QR report session lifetime.
	PublicSessionTTL time.Duration
	// PublicUploadTTL is the quarantine pre-signed PUT lifetime.
	PublicUploadTTL time.Duration

	ReportCaps ReportCaps

	// Support is where the messages of Settings > Support go.
	Support Support

	// Weather is where the temperature at the holy sites comes from.
	Weather Weather

	// AppBaseURL is where people open the web app, without a trailing slash.
	// "{tenant}" stands for the slug of the company. Mailed links and the way
	// back from an identity provider lead there.
	AppBaseURL string
	// SecretsKey encrypts the secrets that companies enter. Empty turns
	// company sign-in off.
	SecretsKey string
	// SSOAllowInsecure admits identity providers without TLS and on private
	// addresses. For tests on one machine only.
	SSOAllowInsecure bool

	// CORSAllowedOrigins lists the browser origins that may call the API,
	// exactly or as "https://*.example.com". Empty allows none.
	CORSAllowedOrigins []string
	// TrustedProxies are the networks whose X-Forwarded-For header is
	// believed. Empty means the API is reached directly.
	TrustedProxies []netip.Prefix
	// Rate limits are per client address and minute; zero disables one.
	RateLimitAuthPerMinute           int
	RateLimitAPIPerMinute            int
	RateLimitPublicReportPerMinute   int
	RateLimitPublicIPQRPerMinute     int
	RateLimitPublicQRGlobalPerMinute int

	LogLevel        slog.Level
	ShutdownTimeout time.Duration
}

// ObjectStore configures the private media bucket.
type ObjectStore struct {
	Endpoint        string
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	PathStyle       bool
	UploadTTL       time.Duration
	DownloadTTL     time.Duration
}

// Enabled reports whether a bucket is configured.
func (o ObjectStore) Enabled() bool {
	return o.Bucket != "" && o.AccessKeyID != "" && o.SecretAccessKey != "" && o.Endpoint != ""
}

// Support configures the mail that carries users' support messages.
type Support struct {
	// To is the inbox of the support team. It is configuration and never
	// part of the code or of an answer to a client.
	To string
	// The OAuth client and the token of the Google account that sends.
	GmailClientID     string
	GmailClientSecret string
	GmailRefreshToken string
	// GmailURL replaces Google's API; tests set it.
	GmailURL string
}

// Enabled reports whether support messages can be delivered.
func (s Support) Enabled() bool { return s.To != "" && s.CanSend() }

// CanSend reports whether there is an account to send mail with.
func (s Support) CanSend() bool {
	return s.GmailClientID != "" && s.GmailClientSecret != "" && s.GmailRefreshToken != ""
}

// Weather configures the weather service.
type Weather struct {
	// Contact is a website or mail address that the weather service can turn
	// to. It is sent along with every question and required by its terms:
	// empty leaves the temperature unknown.
	Contact string
	// URL replaces the public service; tests set it.
	URL string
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
		APIDocsEnabled:   docsEnabled(getenv("API_DOCS_ENABLED"), orDefault(getenv("APP_ENV"), EnvDevelopment)),
		HTTPAddr:         orDefault(getenv("HTTP_ADDR"), listenAddr(getenv("PORT"), ":8090")),
		DatabaseURL:      getenv("DATABASE_URL"),
		PlatformAPIKey:   getenv("PLATFORM_API_KEY"),
		TenantBaseDomain: strings.ToLower(strings.Trim(strings.TrimSpace(getenv("TENANT_BASE_DOMAIN")), ".")),
		QRPublicBaseURL:  strings.TrimRight(strings.TrimSpace(getenv("QR_PUBLIC_BASE_URL")), "/"),
		RedisURL:         strings.TrimSpace(getenv("REDIS_URL")),
		Auth: Auth{
			SigningKey:            getenv("AUTH_SIGNING_KEY"),
			PreviousSigningKey:    getenv("AUTH_SIGNING_KEY_PREVIOUS"),
			PasswordResetDelivery: strings.ToLower(strings.TrimSpace(getenv("PASSWORD_RESET_DELIVERY"))),
		},
		Support: supportFromEnv(getenv),
		Weather: Weather{
			Contact: strings.TrimSpace(getenv("WEATHER_CONTACT")),
			URL:     strings.TrimSpace(getenv("WEATHER_API_URL")),
		},
		SecretsKey:         getenv("SECRETS_KEY"),
		SSOAllowInsecure:   strings.TrimSpace(getenv("SSO_ALLOW_INSECURE")) == "true",
		CORSAllowedOrigins: splitList(getenv("CORS_ALLOWED_ORIGINS")),
	}

	// The QR stickers lead to the same web app.
	cfg.AppBaseURL = orDefault(strings.TrimRight(strings.TrimSpace(getenv("APP_BASE_URL")), "/"), cfg.QRPublicBaseURL)
	if cfg.AppBaseURL != "" && !webAddress(cfg.AppBaseURL) {
		fail("APP_BASE_URL (or QR_PUBLIC_BASE_URL) must be the http(s) address of the web app")
	}
	if k := cfg.SecretsKey; k != "" && len(k) < MinSecretsKeyLength {
		fail("SECRETS_KEY must be at least %d characters", MinSecretsKeyLength)
	}
	if cfg.Env != EnvDevelopment && (cfg.SSOAllowInsecure || cfg.Support.GmailURL != "") {
		fail("SSO_ALLOW_INSECURE and GMAIL_URL are only allowed when APP_ENV=%s", EnvDevelopment)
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
	case ResetDeliveryEmail:
		if !cfg.Support.CanSend() || cfg.AppBaseURL == "" {
			fail("PASSWORD_RESET_DELIVERY=%s needs GMAIL_CLIENT_ID, GMAIL_CLIENT_SECRET, GMAIL_REFRESH_TOKEN and APP_BASE_URL", ResetDeliveryEmail)
		}
	default:
		fail("PASSWORD_RESET_DELIVERY must be empty, %q or %q", ResetDeliveryEmail, ResetDeliveryLog)
	}

	cfg.ObjectStore = objectStoreFromEnv(getenv, cfg.Env, fail)

	cfg.ReportCaps = reportCapsFromEnv(getenv, fail)

	if to := cfg.Support.To; to != "" {
		if _, err := mail.ParseAddress(to); err != nil {
			fail("SUPPORT_EMAIL_TO must be an email address")
		}
	}

	if strings.ContainsAny(cfg.Weather.Contact, "\r\n") {
		fail("WEATHER_CONTACT must be one line")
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
	if cfg.RateLimitPublicReportPerMinute, err = parseInt(getenv("RATE_LIMIT_PUBLIC_REPORT_PER_MINUTE"), 600); err != nil || cfg.RateLimitPublicReportPerMinute < 0 {
		fail("RATE_LIMIT_PUBLIC_REPORT_PER_MINUTE must be a non-negative integer")
	}
	if cfg.RateLimitPublicIPQRPerMinute, err = parseInt(getenv("RATE_LIMIT_PUBLIC_IPQR_PER_MINUTE"), 40); err != nil || cfg.RateLimitPublicIPQRPerMinute < 0 {
		fail("RATE_LIMIT_PUBLIC_IPQR_PER_MINUTE must be a non-negative integer")
	}
	if cfg.RateLimitPublicQRGlobalPerMinute, err = parseInt(getenv("RATE_LIMIT_PUBLIC_QR_GLOBAL_PER_MINUTE"), 120); err != nil || cfg.RateLimitPublicQRGlobalPerMinute < 0 {
		fail("RATE_LIMIT_PUBLIC_QR_GLOBAL_PER_MINUTE must be a non-negative integer")
	}
	if cfg.PublicSessionTTL, err = parseDuration(getenv("PUBLIC_QR_SESSION_TTL"), 8*time.Minute); err != nil || cfg.PublicSessionTTL <= 0 {
		fail("PUBLIC_QR_SESSION_TTL must be a positive duration such as 8m")
	}
	if cfg.PublicUploadTTL, err = parseDuration(getenv("PUBLIC_QR_UPLOAD_TTL"), 90*time.Second); err != nil || cfg.PublicUploadTTL <= 0 {
		fail("PUBLIC_QR_UPLOAD_TTL must be a positive duration such as 90s")
	}
	if cfg.Env != EnvDevelopment && cfg.RedisURL == "" {
		fail("REDIS_URL is required when APP_ENV is not %s (shared sessions / rate limits)", EnvDevelopment)
	}

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration: %w", errors.Join(errs...))
	}
	return cfg, nil
}

// Worker is the configuration of cmd/worker. It needs the database, the bucket
// (to promote quarantined photos). It does not need the
// API-only secrets, so a worker deployment is not forced to carry them.
type Worker struct {
	Env         string
	DatabaseURL string
	DBMaxConns  int32
	ObjectStore ObjectStore
	Interval    time.Duration
	ReportCaps  ReportCaps
	// Support is the account and the inbox of the alarms.
	Support Support
	// Site is the address of the web app, named in the alarms.
	Site string
	// SecretsKey is the same as the API's: the keys of the phone
	// notifications come from it. Empty turns them off.
	SecretsKey string
	// PushContact is how the push services can reach whoever runs this.
	PushContact string
}

// LoadWorker reads the worker's configuration and reports every problem at once.
func LoadWorker(getenv func(string) string) (Worker, error) {
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	w := Worker{
		Env:         orDefault(getenv("APP_ENV"), EnvDevelopment),
		DatabaseURL: getenv("DATABASE_URL"),
		Support:     supportFromEnv(getenv),
		Site:        strings.TrimRight(strings.TrimSpace(getenv("QR_PUBLIC_BASE_URL")), "/"),
		SecretsKey:  strings.TrimSpace(getenv("SECRETS_KEY")),
	}
	if strings.HasPrefix(w.Site, "https://") {
		w.PushContact = w.Site
	}
	w.ReportCaps = reportCapsFromEnv(getenv, fail)
	if w.DatabaseURL == "" {
		fail("DATABASE_URL is required")
	}
	maxConns, err := parseInt(getenv("DB_MAX_CONNS"), 4)
	if err != nil || maxConns < 1 {
		fail("DB_MAX_CONNS must be a positive integer")
	}
	w.DBMaxConns = int32(maxConns)
	w.ObjectStore = objectStoreFromEnv(getenv, w.Env, fail)
	if w.Interval, err = parseDuration(getenv("WORKER_INTERVAL"), 15*time.Second); err != nil || w.Interval < time.Second {
		fail("WORKER_INTERVAL must be a duration of at least 1s such as 15s")
	}
	if len(errs) > 0 {
		return Worker{}, fmt.Errorf("invalid worker configuration: %w", errors.Join(errs...))
	}
	return w, nil
}

func supportFromEnv(getenv func(string) string) Support {
	return Support{
		To:                strings.TrimSpace(getenv("SUPPORT_EMAIL_TO")),
		GmailClientID:     strings.TrimSpace(getenv("GMAIL_CLIENT_ID")),
		GmailClientSecret: strings.TrimSpace(getenv("GMAIL_CLIENT_SECRET")),
		GmailRefreshToken: strings.TrimSpace(getenv("GMAIL_REFRESH_TOKEN")),
		GmailURL:          strings.TrimSpace(getenv("GMAIL_URL")),
	}
}

// ReportCaps are how many new problems an hour may be reported with stickers
// before further ones wait apart as suspicious. Zero is no cap.
type ReportCaps struct{ Camp, Company int }

func reportCapsFromEnv(getenv func(string) string, fail func(string, ...any)) ReportCaps {
	var c ReportCaps
	var err error
	if c.Camp, err = parseInt(getenv("PUBLIC_REPORTS_PER_CAMP_HOUR"), 100); err != nil || c.Camp < 0 {
		fail("PUBLIC_REPORTS_PER_CAMP_HOUR must be a non-negative integer")
	}
	if c.Company, err = parseInt(getenv("PUBLIC_REPORTS_PER_COMPANY_HOUR"), 1000); err != nil || c.Company < 0 {
		fail("PUBLIC_REPORTS_PER_COMPANY_HOUR must be a non-negative integer")
	}
	return c
}

// objectStoreFromEnv reads the bucket settings. Production refuses to run
// without a bucket, and a half-filled bucket setting is always an error.
func objectStoreFromEnv(getenv func(string) string, env string, fail func(string, ...any)) ObjectStore {
	store := ObjectStore{
		Endpoint:        firstNonEmpty(getenv("OBJECT_STORE_ENDPOINT"), getenv("AWS_ENDPOINT_URL")),
		Region:          orDefault(firstNonEmpty(getenv("OBJECT_STORE_REGION"), getenv("AWS_DEFAULT_REGION")), "auto"),
		Bucket:          firstNonEmpty(getenv("OBJECT_STORE_BUCKET"), getenv("AWS_S3_BUCKET_NAME")),
		AccessKeyID:     firstNonEmpty(getenv("OBJECT_STORE_ACCESS_KEY_ID"), getenv("AWS_ACCESS_KEY_ID")),
		SecretAccessKey: firstNonEmpty(getenv("OBJECT_STORE_SECRET_ACCESS_KEY"), getenv("AWS_SECRET_ACCESS_KEY")),
		PathStyle:       pathStyle(firstNonEmpty(getenv("OBJECT_STORE_URL_STYLE"), getenv("AWS_S3_URL_STYLE"))),
	}
	var err error
	if store.UploadTTL, err = parseDuration(getenv("OBJECT_STORE_UPLOAD_TTL"), 15*time.Minute); err != nil || store.UploadTTL <= 0 {
		fail("OBJECT_STORE_UPLOAD_TTL must be a positive duration such as 15m")
	}
	if store.DownloadTTL, err = parseDuration(getenv("OBJECT_STORE_DOWNLOAD_TTL"), 15*time.Minute); err != nil || store.DownloadTTL <= 0 {
		fail("OBJECT_STORE_DOWNLOAD_TTL must be a positive duration such as 15m")
	}
	partial := store.Endpoint != "" || store.Bucket != "" || store.AccessKeyID != "" || store.SecretAccessKey != ""
	switch {
	case store.Enabled():
	case env != EnvDevelopment:
		fail("object store is required when APP_ENV is not %s (set AWS_S3_BUCKET_NAME / AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY / AWS_ENDPOINT_URL)", EnvDevelopment)
	case partial:
		fail("object store is partially configured: set endpoint, bucket, access key and secret together")
	}
	return store
}

func webAddress(raw string) bool {
	u, err := url.Parse(strings.ReplaceAll(raw, "{tenant}", "x"))
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.RawQuery == "" && u.Fragment == ""
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func pathStyle(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "path", "path-style", "true", "1":
		return true
	default:
		return false
	}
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

// docsEnabled decides whether the API documentation is served: an explicit
// true or false wins, otherwise only development serves it.
func docsEnabled(raw, env string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true":
		return true
	case "false":
		return false
	}
	return env == EnvDevelopment
}
