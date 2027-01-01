// Command api is the HTTP API process and the composition root: the only
// place where concrete adapters are chosen and wired to the use cases.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // tenants choose IANA zones; do not depend on the host's zoneinfo

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/omeryilmazbusiness/hajj-cc-be/api"
	announcementhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/announcement/adapter/http"
	announcementpg "github.com/omeryilmazbusiness/hajj-cc-be/internal/announcement/adapter/postgres"
	announcementapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/announcement/app"
	auditpg "github.com/omeryilmazbusiness/hajj-cc-be/internal/audit/adapter/postgres"
	companyhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/company/adapter/http"
	companypg "github.com/omeryilmazbusiness/hajj-cc-be/internal/company/adapter/postgres"
	companyapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/company/app"
	contractorhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/adapter/http"
	contractorpg "github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/adapter/postgres"
	contractorapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/adapter/argon2id"
	identityhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/adapter/http"
	identityjwt "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/adapter/jwt"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/adapter/oidc"
	identitypg "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/adapter/resetlog"
	identityapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	identitydomain "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	mediahttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/media/adapter/http"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/adapter/placedir"
	mediapg "github.com/omeryilmazbusiness/hajj-cc-be/internal/media/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/adapter/qrpng"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/adapter/storebridge"
	mediaapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	mediadomain "github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	notifyhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/adapter/http"
	notifypg "github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/adapter/webpush"
	notifyapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/app"
	pilgrimhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/pilgrim/adapter/http"
	pilgrimpg "github.com/omeryilmazbusiness/hajj-cc-be/internal/pilgrim/adapter/postgres"
	pilgrimapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/pilgrim/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/alarm"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/kv"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/objectstore"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pow"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/secretbox"
	qmshttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/adapter/http"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/adapter/mediaupload"
	qmsplaces "github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/adapter/places"
	qmspg "github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/adapter/scansite"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/adapter/sessionkv"
	qmsapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	satisfactionhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/satisfaction/adapter/http"
	satisfactionpg "github.com/omeryilmazbusiness/hajj-cc-be/internal/satisfaction/adapter/postgres"
	satisfactionscan "github.com/omeryilmazbusiness/hajj-cc-be/internal/satisfaction/adapter/scan"
	satisfactionapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/satisfaction/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/tenantctx"
	supporthttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/support/adapter/http"
	supportapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/support/app"
	tenancyhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/adapter/http"
	tenancypg "github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/adapter/postgres"
	tenancyapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/app"
	tenancydomain "github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/domain"
	topologyhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/adapter/http"
	topologypg "github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/adapter/postgres"
	topologyapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	weatherhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/weather/adapter/http"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/weather/adapter/metno"
	weatherapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/weather/app"
	workhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/work/adapter/http"
	workpg "github.com/omeryilmazbusiness/hajj-cc-be/internal/work/adapter/postgres"
	workapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/work/app"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "api:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string, logOutput io.Writer) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(logOutput, &slog.HandlerOptions{Level: cfg.LogLevel}))

	pool, err := pg.Connect(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := pg.AssertRLSEnforced(ctx, pool); err != nil {
		return err
	}

	handler, err := newHandler(cfg, log, pool)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ListenAndServe() }()
	log.Info("api listening", slog.String("addr", cfg.HTTPAddr), slog.String("env", cfg.Env))

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

const (
	// refreshReuseGrace is how long the previous refresh token is still
	// honoured after a rotation. On a poor field connection the response to
	// a refresh can be lost; the client then retries with the token it still
	// has, and that must not be mistaken for theft.
	refreshReuseGrace = 30 * time.Second
	passwordResetTTL  = 30 * time.Minute
)

// newHandler wires the modules and returns the root HTTP handler.
func newHandler(cfg config.Config, log *slog.Logger, pool *pgxpool.Pool) (http.Handler, error) {
	db := pg.NewDB(pool)
	rsp := httpx.NewResponder(log)
	mux := http.NewServeMux()
	auditLog := auditpg.NewRecorder(db)

	cors, err := httpx.NewCORSPolicy(cfg.CORSAllowedOrigins)
	if err != nil {
		return nil, fmt.Errorf("CORS_ALLOWED_ORIGINS: %w", err)
	}

	// --- tenancy ---
	tenants := tenancypg.NewRepository(db)
	cachedTenants := tenancyapp.NewCachingSlugFinder(tenants, cfg.TenantCacheTTL, time.Now)

	sources := []tenancyhttp.IdentifierSource{tenancyhttp.HeaderSource{Header: tenancyhttp.TenantHeader}}
	if cfg.TenantBaseDomain != "" {
		// The host is authoritative when it names a tenant; the header only
		// applies on hosts that do not.
		sources = append([]tenancyhttp.IdentifierSource{tenancyhttp.SubdomainSource{BaseDomain: cfg.TenantBaseDomain}}, sources...)
	}
	requireTenant := tenancyhttp.RequireTenant(rsp, tenancyapp.NewResolveTenant(cachedTenants), sources...)
	tenancyhttp.NewTenantHandler(rsp).Register(mux, requireTenant)

	// --- identity ---
	users := identitypg.NewUserRepository(db)
	sessions := identitypg.NewSessionRepository(db)
	roles := identitypg.NewRoleRepository(db)
	hasher := argon2id.New(argon2id.DefaultParams)
	tokens, err := identityjwt.New(cfg.Auth.SigningKey, cfg.Auth.PreviousSigningKey, cfg.Auth.AccessTTL)
	if err != nil {
		return nil, err
	}
	policy := identityapp.Policy{
		Lockout:  identitydomain.LockoutPolicy{MaxFailedLogins: cfg.Auth.MaxFailedLogins, LockDuration: cfg.Auth.LockoutDuration},
		Session:  identitydomain.SessionPolicy{TTL: cfg.Auth.RefreshTTL, RememberTTL: cfg.Auth.RememberTTL, ReuseGrace: refreshReuseGrace},
		ResetTTL: passwordResetTTL,
	}
	login, err := identityapp.NewLogin(db, users, sessions, hasher, tokens, auditLog, policy, time.Now)
	if err != nil {
		return nil, err
	}
	authenticate := identityapp.NewAuthenticate(db, tokens, users, time.Now)

	var credentialLimiter *httpx.RateLimiter
	if cfg.RateLimitAuthPerMinute > 0 {
		// A small burst: a person mistyping a password a few times in a row
		// is not an attack, a sustained stream of attempts is.
		credentialLimiter = httpx.NewRateLimiter(cfg.RateLimitAuthPerMinute, max(cfg.RateLimitAuthPerMinute/4, 5), time.Now)
	}
	guards := identityhttp.Guards{
		Tenant:          requireTenant,
		Authenticated:   identityhttp.Authenticate(rsp, authenticate, false),
		Session:         identityhttp.Authenticate(rsp, authenticate, true),
		CredentialLimit: httpx.RateLimit(rsp, credentialLimiter, httpx.ByClientIP),
	}

	identityhttp.NewAuthHandler(rsp,
		login,
		identityapp.NewRefreshSession(db, sessions, users, tokens, auditLog, policy, time.Now),
		identityapp.NewLogout(db, sessions, auditLog, time.Now),
		identityapp.NewLogoutAll(db, sessions, auditLog, time.Now),
		identityapp.NewChangePassword(db, users, sessions, hasher, auditLog, policy, time.Now),
	).Register(mux, guards)
	identityhttp.NewRoleHandler(rsp,
		identityapp.NewCreateRole(db, roles, auditLog, time.Now),
		identityapp.NewUpdateRole(db, roles, auditLog, time.Now),
		identityapp.NewSetRolePermissions(db, roles, auditLog, time.Now),
		identityapp.NewDeleteRole(db, roles, auditLog, time.Now),
		identityapp.NewRoleQueries(db, roles),
	).Register(mux, guards)

	// --- support ---
	mailClient := newGmail(cfg.Support)
	if !cfg.Support.Enabled() {
		log.Warn("SUPPORT_EMAIL_TO or a GMAIL_* value is not set: support messages are refused with support_unavailable")
	}
	// A few messages in a row are fine, a stream of them is not. Keyed on the
	// user: a whole office can sit behind one address.
	supportLimiter := httpx.NewRateLimiter(1, 5, time.Now)
	supporthttp.NewHandler(rsp,
		supportapp.NewSendMessage(supportSenders{profile: identityapp.NewGetProfile(db, users)}, newSupportMailer(cfg.Support, mailClient)),
	).Register(mux, guards.Tenant, guards.Authenticated, httpx.RateLimit(rsp, supportLimiter, supporthttp.ByUser))

	// --- notifications on the phone; the worker sends them ---
	pushKey := ""
	if cfg.SecretsKey != "" {
		keys, err := webpush.KeysFrom(cfg.SecretsKey)
		if err != nil {
			return nil, err
		}
		pushKey = keys.Public()
	}
	notifyhttp.NewHandler(rsp, notifyapp.NewDevices(db, notifypg.NewStore(db), pushKey, time.Now)).Register(mux, guards.Tenant, guards.Authenticated)

	// --- weather ---
	var weatherSource weatherapp.Source
	if cfg.Weather.Contact != "" {
		weatherSource = metno.New(cfg.Weather.URL, cfg.Weather.Contact)
	} else {
		log.Warn("WEATHER_CONTACT is not set: the temperature is answered with weather_unavailable")
	}
	weatherhttp.NewHandler(rsp, weatherapp.NewService(weatherSource, log, time.Now)).Register(mux, guards.Tenant, guards.Authenticated)

	// --- media / object storage (Railway Buckets) ---
	var mediaStore mediaapp.Store
	if cfg.ObjectStore.Enabled() {
		s3, err := objectstore.NewS3(objectstore.Config{
			Endpoint:        cfg.ObjectStore.Endpoint,
			Region:          cfg.ObjectStore.Region,
			Bucket:          cfg.ObjectStore.Bucket,
			AccessKeyID:     cfg.ObjectStore.AccessKeyID,
			SecretAccessKey: cfg.ObjectStore.SecretAccessKey,
			PathStyle:       cfg.ObjectStore.PathStyle,
		})
		if err != nil {
			return nil, fmt.Errorf("object store: %w", err)
		}
		mediaStore = storebridge.Bridge{Inner: s3}
		// Phones upload photos straight to the bucket, which refuses other origins
		// until it is told. Without this the API still works, so it is no reason to stop.
		if len(cfg.CORSAllowedOrigins) > 0 {
			corsCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := s3.AllowOrigins(corsCtx, cfg.CORSAllowedOrigins); err != nil {
				log.Warn("the bucket did not accept the browser origins", slog.String("error", err.Error()))
			}
			cancel()
		}
		log.Info("object store enabled",
			slog.String("bucket", cfg.ObjectStore.Bucket),
			slog.String("endpoint", cfg.ObjectStore.Endpoint),
		)
	} else {
		log.Warn("object store is not configured: media uploads return media_store_disabled")
	}
	mediaUploads := mediaapp.NewUploads(mediaStore, cfg.ObjectStore.UploadTTL, cfg.ObjectStore.DownloadTTL, time.Now)
	mediahttp.NewHandler(rsp, mediaUploads).Register(mux, guards.Tenant, guards.Authenticated)
	// Work on pictures is heavy: going through a list of people one after the
	// other is fine, a stream of pictures is not.
	limitPictures := httpx.RateLimit(rsp, httpx.NewRateLimiter(30, 30, time.Now), supporthttp.ByUser)

	// --- topology ---
	seasons := topologypg.NewSeasonRepository(db)
	sectors := topologypg.NewSectorRepository(db)
	regions := topologypg.NewRegionRepository(db)
	camps := topologypg.NewCampRepository(db)
	tents := topologypg.NewTentRepository(db)
	contractors := topologypg.NewContractorRepository(db)
	locator := topologyapp.NewLocator(sectors, regions, camps, tents)
	var contractorHandler *contractorhttp.Handler
	topologyhttp.NewHandler(rsp,
		topologyapp.NewSeasons(db, seasons, auditLog, time.Now),
		topologyapp.NewSectors(db, sectors, tents, auditLog, time.Now),
		topologyapp.NewRegions(db, sectors, regions, tents, auditLog, time.Now),
		topologyapp.NewCamps(db, regions, seasons, camps, tents, auditLog, time.Now),
		topologyapp.NewTents(db, camps, sectors, regions, contractors, seasons, tents, auditLog, time.Now),
		topologyapp.NewContractors(db, contractors, auditLog, time.Now).WithLogos(mediaUploads, log),
		// The contractor module is built further down.
		func(ctx context.Context, id uuid.UUID, profile json.RawMessage) error {
			return contractorHandler.NewContractorProfile(ctx, id, profile)
		},
		mediaUploads, limitPictures,
	).Register(mux, guards.Tenant, guards.Authenticated)

	// --- QR ---
	qrLabels := mediapg.NewLabelRepository(db)
	qrAssets := mediapg.NewAssetRepository(db)
	qrPlaces := placedir.New(tents, camps, regions, sectors)
	qrSvc := mediaapp.NewQRService(db, qrLabels, qrAssets, qrPlaces, mediaStore, qrpng.Renderer{}, cfg.QRPublicBaseURL, cfg.ObjectStore.DownloadTTL, time.Now)
	qrHTTP := mediahttp.NewQRHandler(rsp, qrSvc)
	qrHTTP.Register(mux, guards.Tenant, guards.Authenticated)
	qrHTTP.RegisterResolve(mux) // public scan: token is the capability

	// --- work management (M4 engine + M5 programs + multi-site units) ---
	slaProfiles := workpg.NewSLARepository(db)
	workTasks := workpg.NewTaskRepository(db)
	workUnits := workpg.NewUnitRepository(db)
	workBatches := workpg.NewBatchRepository(db)
	workEvidence := workpg.NewEvidenceRepository(db)
	outbox := workpg.NewOutboxRepository(db)
	places := tentPlaceEnumerator{tents: tents}
	taskLog := workpg.NewLogRepository(db)
	tasksUC := workapp.NewTasks(db, workTasks, workUnits, slaProfiles, workEvidence, outbox, locator, places, auditLog, time.Now).WithLog(taskLog).WithSuperiors(superiorIDs{users})
	if mediaStore != nil {
		tasksUC.WithObjectStore(mediaUploads, mediadomain.CheckEvidenceKey).WithMediaLinks(mediaUploads)
	}
	workhttp.NewHandler(rsp,
		workapp.NewSLAProfiles(db, slaProfiles, auditLog, time.Now),
		tasksUC,
		workapp.NewPrograms(db, workBatches, workTasks, workUnits, slaProfiles, outbox, locator, places, auditLog, time.Now).WithLog(taskLog),
	).Register(mux, guards.Tenant, guards.Authenticated)

	// --- QMS issues (shared: report = issue) + hardened public QR intake ---
	mediaUploadBridge := mediaupload.Bridge{Uploads: mediaUploads}
	var kvStore kv.Store = kv.NewMemory(time.Now)
	if cfg.RedisURL != "" {
		rds, err := kv.OpenRedis(cfg.RedisURL)
		if err != nil {
			return nil, fmt.Errorf("redis: %w", err)
		}
		kvStore = rds
		log.Info("redis enabled for QR sessions and public rate limits")
	} else {
		log.Warn("REDIS_URL unset: using in-process KV for QR sessions (single-node only)")
	}
	qmsIssues := qmsapp.NewIssues(
		db, qmspg.NewIssueRepository(db),
		qmsplaces.New(locator, tents, camps, regions, sectors),
		qmspg.NewStaffRouter(db),
		mediaUploads, qmspg.NewOutbox(db), auditLog, time.Now,
	).EnableHardenedPublic(
		scansite.Bridge{Labels: qrLabels},
		sessionkv.Bridge{Store: kvStore},
		pow.New(cfg.Auth.SigningKey, time.Now),
		mediaUploadBridge,
		qmspg.NewReadyIssueRepository(db),
		qmsapp.SessionConfig{
			TTL: cfg.PublicSessionTTL, UploadTTL: cfg.PublicUploadTTL,
			IPQRLimit: cfg.RateLimitPublicIPQRPerMinute, QRGlobalLimit: cfg.RateLimitPublicQRGlobalPerMinute,
		},
	)
	// Human classification keeps an append-only history.
	qmsIssues.WithClassificationLog(qmspg.NewClassificationLog(db)).WithMediaLinks(mediaUploads).
		WithReportCaps(qmsapp.ReportCaps(cfg.ReportCaps))

	// --- M9 Contractor Profiles, Contracts, Documents, Portfolio, KPI & Portal ---
	contractorRepo := contractorpg.NewRepository(db)
	contractorSvc := contractorapp.NewService(contractorapp.Deps{
		Tx:          db,
		Contractors: contractorRepo,
		Profiles:    contractorRepo,
		Contracts:   contractorRepo,
		Documents:   contractorpg.NewDocumentRepository(db),
		Members:     contractorRepo,
		Analytics:   contractorRepo,
		Objects:     mediaUploads,
		Log:         auditLog,
		Now:         time.Now,
	})
	contractorHandler = contractorhttp.NewHandler(rsp, contractorSvc.WithFileLinks(mediaUploads))
	contractorHandler.Register(mux, guards.Tenant, guards.Authenticated)

	// --- company profile ---
	companyhttp.NewHandler(rsp, companyapp.NewService(db, companypg.NewRepository(db), auditLog, time.Now, func(ctx context.Context) {
		if tenant, ok := tenantctx.From(ctx); ok {
			cachedTenants.Invalidate(tenancydomain.Slug(tenant.Slug))
		}
	})).Register(mux, guards.Tenant, guards.Authenticated)

	// --- M10 Announcements ---
	announcementRepo := announcementpg.NewRepository(db)
	announcementSvc := announcementapp.NewService(announcementapp.Deps{
		Tx:            db,
		Announcements: announcementRepo,
		Recipients:    announcementRepo,
		Audience:      announcementRepo,
		Outbox:        announcementpg.NewOutboxWriter(db),
		Log:           auditLog,
		Now:           time.Now,
	})
	announcementhttp.NewHandler(rsp, announcementSvc).Register(mux, guards.Tenant, guards.Authenticated)

	// --- M11 Pilgrim Experience ---
	pilgrimRepo := pilgrimpg.NewRepository(db)
	pilgrimSvc := pilgrimapp.NewService(pilgrimapp.Deps{
		Tx:       db,
		QR:       pilgrimRepo,
		Sessions: pilgrimRepo,
		Guides:   pilgrimRepo,
		Requests: pilgrimRepo,
		Outbox:   pilgrimRepo,
		Log:      auditLog,
		Now:      time.Now,
	})
	var pilgrimLimit httpx.Middleware
	if cfg.RateLimitPublicReportPerMinute > 0 {
		pilgrimLimiter := httpx.NewRateLimiter(
			cfg.RateLimitPublicReportPerMinute,
			max(cfg.RateLimitPublicReportPerMinute/6, 5),
			time.Now,
		)
		pilgrimLimit = httpx.RateLimit(rsp, pilgrimLimiter, httpx.ByClientIP)
	}
	pilgrimhttp.NewHandler(rsp, pilgrimSvc).Register(mux, pilgrimLimit, guards.Tenant, guards.Authenticated)

	qmshttp.NewReadyHandler(rsp, qmsapp.NewReadyIssues(db, qmspg.NewReadyIssueRepository(db), auditLog, time.Now)).
		Register(mux, guards.Tenant, guards.Authenticated)
	qmsHandler := qmshttp.NewHandler(rsp, qmsIssues)
	qmsHandler.Register(mux, guards.Tenant, guards.Authenticated)
	var publicReportLimit httpx.Middleware
	if cfg.RateLimitPublicReportPerMinute > 0 {
		publicReportLimiter := httpx.NewRateLimiter(
			cfg.RateLimitPublicReportPerMinute,
			max(cfg.RateLimitPublicReportPerMinute/6, 3),
			time.Now,
		)
		publicReportLimit = httpx.RateLimit(rsp, publicReportLimiter, httpx.ByClientIP)
	}
	// --- how pilgrims rate their stay, on the same page and behind the same bot check ---
	satisfaction := satisfactionhttp.NewHandler(rsp, satisfactionapp.NewService(db, satisfactionpg.NewRepository(db),
		satisfactionscan.Bridge{Sites: scansite.Bridge{Labels: qrLabels}, Sessions: qmsIssues}, time.Now))
	satisfaction.Register(mux, guards.Tenant, guards.Authenticated)
	refused := &alarm.Refusals{}
	publicGuards := []httpx.Middleware{refused.Count}
	if publicReportLimit != nil {
		publicGuards = append(publicGuards, publicReportLimit)
	}
	qmsHandler.RegisterPublic(mux, publicGuards...)
	satisfaction.RegisterPublic(mux, publicGuards...)
	// For as long as the process lives.
	go refused.Watch(context.Background(), alarm.New(log, alarmMail(cfg.Support, mailClient), cfg.QRPublicBaseURL, time.Now), refusedPerMinute, time.Minute, refusedWords)

	// --- identity: user management, which needs to know the tree ---
	resets := identitypg.NewResetRepository(db)
	ssoStore := identitypg.NewSSORepository(db)
	staffDeps := identityapp.StaffDeps{
		Tx: db, Users: users, Roles: roles, Sessions: sessions, Resets: resets, Links: ssoStore,
		Directory: scopeDirectory{nodes: locator},
		Hasher:    hasher, Log: auditLog, Now: time.Now,
	}
	staff, err := identityapp.NewStaff(staffDeps)
	if err != nil {
		return nil, err
	}
	photos, err := identityapp.NewPhotos(staffDeps, mediaUploads, log)
	if err != nil {
		return nil, err
	}
	identityhttp.NewProfileHandler(rsp, identityapp.NewGetProfile(db, users), identityapp.NewGetSuperiors(db, users), mediaUploads).Register(mux, guards)
	identityhttp.NewUserHandler(rsp, staff, mediaUploads).Register(mux, guards)
	identityhttp.NewPhotoHandler(rsp, photos, mediaUploads).Register(mux, guards, limitPictures)

	var resetSender identityapp.PasswordResetSender
	switch cfg.Auth.PasswordResetDelivery {
	case config.ResetDeliveryLog:
		log.Warn("password reset tokens are written to the log: development only")
		resetSender = resetlog.New(log)
	case config.ResetDeliveryEmail:
		resetSender = passwordMailer{client: mailClient, webApp: cfg.AppBaseURL, log: log, pause: 2 * time.Second}
	default:
		log.Info("PASSWORD_RESET_DELIVERY is not set: self-service password reset is disabled")
	}
	if resetSender != nil {
		identityhttp.NewPasswordResetHandler(rsp,
			identityapp.NewRequestPasswordReset(db, users, resets, resetSender, auditLog, policy, time.Now),
			identityapp.NewResetPassword(db, users, resets, sessions, hasher, resetSender, auditLog, time.Now),
		).Register(mux, guards)
	}

	// --- identity: sign-in with the account of the company ---
	ssoDeps := identityapp.SSODeps{
		Tx: db, Store: ssoStore, Users: users, Login: login, Gateway: oidc.New(cfg.SSOAllowInsecure, time.Now),
		AllowInsecure: cfg.SSOAllowInsecure, Audit: auditLog, Log: log, Now: time.Now,
		RedirectURI: func(slug string) string {
			if cfg.AppBaseURL == "" {
				return ""
			}
			return webAppURL(cfg.AppBaseURL, slug) + "/sso/callback"
		},
	}
	if cfg.SecretsKey != "" {
		box, err := secretbox.New(cfg.SecretsKey)
		if err != nil {
			return nil, err
		}
		ssoDeps.Box = box
	} else {
		log.Info("SECRETS_KEY is not set: company sign-in is disabled")
	}
	identityhttp.NewSSOHandler(rsp, identityapp.NewSSO(ssoDeps), resetSender != nil).Register(mux, guards)

	// --- control plane ---
	if cfg.PlatformAPIKey == "" {
		log.Warn("PLATFORM_API_KEY is not set: the control-plane API is disabled")
	} else {
		admins := adminCreator{add: identityapp.NewAddAdministrator(db, users, roles, hasher, auditLog, time.Now)}
		tenancyhttp.NewPlatformHandler(rsp,
			tenancyapp.NewProvisionTenant(db, tenants, admins, time.Now),
			tenancyapp.NewAddTenantAdmin(db, tenants, admins),
			tenancyapp.NewChangeTenantStatus(db, tenants, cachedTenants, time.Now),
			tenancyapp.NewTenantQueries(tenants),
		).Register(mux, httpx.BearerAuth(rsp, cfg.PlatformAPIKey))
	}

	// --- operational endpoints ---
	mux.Handle("GET /healthz", rsp.Handle(func(w http.ResponseWriter, _ *http.Request) error {
		return httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}))
	mux.Handle("GET /readyz", rsp.Handle(func(w http.ResponseWriter, r *http.Request) error {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := pool.Ping(ctx); err != nil {
			return fmt.Errorf("readiness: %w", err)
		}
		return httpx.JSON(w, http.StatusOK, map[string]string{"status": "ready"})
	}))
	if cfg.APIDocsEnabled {
		mux.Handle("GET /openapi.yaml", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/yaml")
			_, _ = w.Write(api.OpenAPI)
		}))
		mux.Handle("GET /docs", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(api.SwaggerUI)
		}))
	}

	var apiLimiter *httpx.RateLimiter
	if cfg.RateLimitAPIPerMinute > 0 {
		// Generous on purpose: a whole camp office can sit behind one
		// address. This limit stops runaway clients, not people.
		apiLimiter = httpx.NewRateLimiter(cfg.RateLimitAPIPerMinute, max(cfg.RateLimitAPIPerMinute/4, 20), time.Now)
	}

	return httpx.Chain(rsp.Routes(mux),
		httpx.RequestID(),
		httpx.AccessLog(log),
		httpx.Recover(log),
		httpx.RequestInfo(httpx.NewClientIPResolver(cfg.TrustedProxies).WithLog(log)),
		// CORS runs before the limits so that a refusal still carries the
		// headers a browser needs to show it to the calling page.
		httpx.CORS(cors),
		securityHeaders(),
		exceptProbes(httpx.RateLimit(rsp, apiLimiter, httpx.ByClientIP)),
	), nil
}

// securityHeaders marks every API answer as data that must not be sniffed,
// framed or cached by intermediaries, and tells browsers to keep using HTTPS
// when the request came in over it (directly or through the edge proxy). The docs page
// is development-only and loads its own assets, so it is left alone.
func securityHeaders() httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Cross-Origin-Resource-Policy", "same-site")
			if r.URL.Path != "/docs" {
				h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
			}
			if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
				h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// exceptProbes keeps a middleware away from the health endpoints: an
// orchestrator that is throttled concludes the instance is dead.
func exceptProbes(mw httpx.Middleware) httpx.Middleware {
	return func(next http.Handler) http.Handler {
		wrapped := mw(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
				next.ServeHTTP(w, r)
				return
			}
			wrapped.ServeHTTP(w, r)
		})
	}
}

// adminCreator lets the tenancy module create a tenant's administrator
// without knowing the identity module: it adapts identity's use case to the
// port tenancy declares.
type adminCreator struct {
	add *identityapp.AddAdministrator
}

func (a adminCreator) CreateAdmin(ctx context.Context, tenantID uuid.UUID, admin tenancyapp.AdminCommand) (tenancyapp.AdminAccount, error) {
	created, err := a.add.Execute(ctx, identityapp.AddAdministratorCommand{
		TenantID: tenantID,
		FullName: admin.FullName,
		Email:    admin.Email,
		Phone:    admin.Phone,
	})
	if err != nil {
		return tenancyapp.AdminAccount{}, err
	}
	return tenancyapp.AdminAccount{UserID: created.UserID, TemporaryPassword: created.TemporaryPassword}, nil
}

// scopeDirectory lets the identity module find out where an organization
// node is without knowing the topology module: it adapts topology's locator
// to the port identity declares.
type scopeDirectory struct {
	nodes *topologyapp.Locator
}

func (d scopeDirectory) Locate(ctx context.Context, kind scope.Kind, id uuid.UUID) (scope.Path, error) {
	path, err := d.nodes.Locate(ctx, kind, id)
	if apperr.KindOf(err) == apperr.KindNotFound {
		return scope.Path{}, identitydomain.ErrScopeNotFound
	}
	return path, err
}

// superiorIDs tells the work module who is above somebody.
type superiorIDs struct{ users *identitypg.UserRepository }

func (s superiorIDs) SuperiorIDs(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	found, err := s.users.ListSuperiors(ctx, userID)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(found))
	for _, f := range found {
		ids = append(ids, f.User.ID)
	}
	return ids, nil
}

// tentPlaceEnumerator expands a camp into tent paths for multi-site tasks.
type tentPlaceEnumerator struct {
	tents *topologypg.TentRepository
}

func (e tentPlaceEnumerator) ListTentPaths(ctx context.Context, campID uuid.UUID) ([]scope.Path, error) {
	const pageSize = 500
	out := make([]scope.Path, 0, pageSize)
	var after uuid.UUID
	for {
		page, err := e.tents.List(ctx, topologyapp.TentFilter{
			Visible: scope.All(), CampID: campID, After: after, Limit: pageSize,
		})
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, t := range page {
			out = append(out, t.Path())
		}
		if len(page) < pageSize {
			break
		}
		after = page[len(page)-1].ID
	}
	return out, nil
}
