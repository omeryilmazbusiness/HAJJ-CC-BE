package migrations_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
)

// Tenant isolation must not depend on every author remembering it. Any table
// with a tenant_id column that is not protected by forced row-level security
// fails this test, whichever module added it.
func TestEveryTenantOwnedTableEnforcesRLS(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.App(t)

	rows, err := pool.Query(ctx, `
		SELECT c.relname
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public'
		  AND c.relkind IN ('r', 'p')
		  AND EXISTS (
		      SELECT 1 FROM pg_attribute a
		      WHERE a.attrelid = c.oid AND a.attname = 'tenant_id' AND NOT a.attisdropped)
		  AND NOT (c.relrowsecurity AND c.relforcerowsecurity)
		ORDER BY c.relname`)
	if err != nil {
		t.Fatalf("inspect catalog: %v", err)
	}
	unprotected, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("inspect catalog: %v", err)
	}
	if len(unprotected) > 0 {
		t.Errorf("tables with tenant_id but without forced row-level security: %v\n"+
			"call app_enable_tenant_rls('<table>') in the migration that creates them", unprotected)
	}
}
