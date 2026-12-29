// Package pg is the PostgreSQL platform layer: connection pool, transaction
// management with tenant scoping, and schema migrations.
package pg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Querier is the subset of pgx shared by a pool and a transaction, so that
// repositories work the same inside and outside a transaction.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// appRole is the NOLOGIN group role migrations grant to. The API must run as
// this role (or a LOGIN member of it) so row-level security applies.
const appRole = "hajjcc_app"

// Connect opens a pool and verifies that the database is reachable. Hosted
// Postgres often hands out a superuser DSN; each connection then assumes
// appRole so tenant RLS is not silently skipped.
func Connect(ctx context.Context, dsn string, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	if maxConns > 0 {
		cfg.MaxConns = maxConns
	}
	cfg.AfterConnect = assumeAppRole
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create database pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// assumeAppRole leaves a non-exempt session alone. When the DSN user bypasses
// RLS, it ensures appRole exists and SET ROLEs to it for the life of the
// connection. Prefer a real restricted LOGIN role in production; this path
// exists so managed Postgres URLs (user=postgres) still enforce tenant RLS.
func assumeAppRole(ctx context.Context, conn *pgx.Conn) error {
	var role string
	var superuser, bypass bool
	err := conn.QueryRow(ctx,
		"SELECT rolname, rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user",
	).Scan(&role, &superuser, &bypass)
	if err != nil {
		return fmt.Errorf("inspect database role: %w", err)
	}
	if !superuser && !bypass {
		return nil
	}
	if _, err := conn.Exec(ctx, `
		DO $$
		BEGIN
		    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '`+appRole+`') THEN
		        CREATE ROLE `+appRole+` NOLOGIN;
		    END IF;
		    -- Only when needed: two new connections granting at once fail with
		    -- "tuple concurrently updated".
		    IF NOT has_schema_privilege('`+appRole+`', 'public', 'USAGE') THEN
		        GRANT USAGE ON SCHEMA public TO `+appRole+`;
		    END IF;
		END
		$$;
	`); err != nil {
		return fmt.Errorf("ensure %s role: %w", appRole, err)
	}
	if _, err := conn.Exec(ctx, "SET ROLE "+appRole); err != nil {
		return fmt.Errorf("assume %s (connected as %q which bypasses RLS): %w", appRole, role, err)
	}
	return nil
}

// ErrNoTenantScope means a tenant-owned repository ran outside WithinTenantTx.
// It is a programming error, not something a client can cause.
var ErrNoTenantScope = errors.New("pg: tenant-owned data accessed outside a tenant-scoped transaction")

// ErrTenantScopeMismatch means code tried to switch tenant, or to start
// tenant-scoped work, inside an already running transaction.
var ErrTenantScopeMismatch = errors.New("pg: transaction is already bound to a different scope")

// DB hands out the right Querier for a context and runs transactions.
type DB struct {
	pool *pgxpool.Pool
}

func NewDB(pool *pgxpool.Pool) *DB { return &DB{pool: pool} }

type txKey struct{}

type txState struct {
	tx       pgx.Tx
	tenantID uuid.UUID // uuid.Nil for a control-plane transaction
}

func txFrom(ctx context.Context) *txState {
	st, _ := ctx.Value(txKey{}).(*txState)
	return st
}

// Querier returns the transaction bound to ctx, or the pool when there is
// none. Use it for control-plane tables that are not tenant-owned.
func (db *DB) Querier(ctx context.Context) Querier {
	if st := txFrom(ctx); st != nil {
		return st.tx
	}
	return db.pool
}

// TenantQuerier returns the tenant-scoped transaction bound to ctx.
// Repositories of tenant-owned tables must use it: row-level security would
// hide every row anyway, but failing loudly finds the bug sooner.
func (db *DB) TenantQuerier(ctx context.Context) (Querier, error) {
	st := txFrom(ctx)
	if st == nil || st.tenantID == uuid.Nil {
		return nil, ErrNoTenantScope
	}
	return st.tx, nil
}

// WithinTx runs fn in a transaction, joining the one already bound to ctx if
// there is one. fn's error rolls the transaction back.
func (db *DB) WithinTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if txFrom(ctx) != nil {
		return fn(ctx)
	}
	return db.begin(ctx, uuid.Nil, fn)
}

// WithinTenantTx runs fn in a transaction that can only see and write rows of
// the given tenant. The tenant id is bound with a transaction-local setting,
// so it can never leak to the next user of a pooled connection.
func (db *DB) WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error {
	if tenantID == uuid.Nil {
		return ErrNoTenantScope
	}
	if st := txFrom(ctx); st != nil {
		if st.tenantID != tenantID {
			return ErrTenantScopeMismatch
		}
		return fn(ctx)
	}
	return db.begin(ctx, tenantID, fn)
}

func (db *DB) begin(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error {
	return pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		if tenantID != uuid.Nil {
			if _, err := tx.Exec(ctx, "SELECT set_config('app.tenant_id', $1, true)", tenantID.String()); err != nil {
				return fmt.Errorf("bind tenant to transaction: %w", err)
			}
		}
		return fn(context.WithValue(ctx, txKey{}, &txState{tx: tx, tenantID: tenantID}))
	})
}

// AssertRLSEnforced fails if the connected role is exempt from row-level
// security. Tenant isolation rests on RLS, and superusers and BYPASSRLS roles
// skip it silently, so the API must refuse to run as one.
func AssertRLSEnforced(ctx context.Context, q Querier) error {
	var role string
	var superuser, bypass bool
	err := q.QueryRow(ctx,
		"SELECT rolname, rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user",
	).Scan(&role, &superuser, &bypass)
	if err != nil {
		return fmt.Errorf("inspect database role: %w", err)
	}
	if superuser || bypass {
		return fmt.Errorf("database role %q bypasses row-level security (superuser=%t, bypassrls=%t): "+
			"connect the API with a restricted role", role, superuser, bypass)
	}
	return nil
}

const uniqueViolation = "23505"

// IsUniqueViolation reports whether err is a unique-constraint violation on
// the named constraint or index.
func IsUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == constraint
}

func hasCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}
