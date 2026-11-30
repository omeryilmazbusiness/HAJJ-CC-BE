// Command api is the HTTP API process and the composition root: the only
// place where concrete adapters are chosen and wired to the use cases.
package main

import (
	"context"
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

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	tenancyhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/adapter/http"
	tenancypg "github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/adapter/postgres"
	tenancyapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/app"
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

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           newHandler(cfg, log, pool),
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

// newHandler wires the modules and returns the root HTTP handler.
func newHandler(cfg config.Config, log *slog.Logger, pool *pgxpool.Pool) http.Handler {
	db := pg.NewDB(pool)
	rsp := httpx.NewResponder(log)
	mux := http.NewServeMux()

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

	if cfg.PlatformAPIKey == "" {
		log.Warn("PLATFORM_API_KEY is not set: the control-plane API is disabled")
	} else {
		tenancyhttp.NewPlatformHandler(rsp,
			tenancyapp.NewProvisionTenant(tenants, time.Now),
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

	return httpx.Chain(rsp.Routes(mux),
		httpx.RequestID(),
		httpx.AccessLog(log),
		httpx.Recover(log),
	)
}
