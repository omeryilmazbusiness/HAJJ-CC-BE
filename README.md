# Hajj-cc-be

Multi-tenant backend for the Hajj camp operations platform. Go, PostgreSQL.

Analysis, module roadmap and architecture decisions: [docs/backend-analysis.md](docs/backend-analysis.md).

## Run locally

Requires Go 1.26+ and PostgreSQL 16 (Docker, or your own server with
`scripts/dev-roles.sql` applied).

```sh
cp .env.example .env      # then set PLATFORM_API_KEY: openssl rand -hex 32
make db-up
make migrate
make run                  # http://localhost:8090
```

```sh
# Provision a tenant (control plane)
curl -H "Authorization: Bearer $PLATFORM_API_KEY" \
     -d '{"slug":"peken","name":"Peken","default_locale":"tr","timezone":"Asia/Riyadh"}' \
     localhost:8090/platform/v1/tenants

# Call the tenant plane as that tenant
curl -H "X-Tenant: peken" localhost:8090/api/v1/tenant
```

## Test

```sh
make test               # unit and architecture tests, no database needed
make test-integration   # everything, against the database in .env
make check              # gofmt, vet and all tests
```

## Adding a tenant-owned table

Every table that belongs to a tenant has a `tenant_id uuid NOT NULL` column and
ends its migration with:

```sql
SELECT app_enable_tenant_rls('my_table');
GRANT SELECT, INSERT, UPDATE, DELETE ON my_table TO hajjcc_app;
```

Read and write it only inside `db.WithinTenantTx`, through `db.TenantQuerier`.
`migrations/migrations_test.go` fails if a table with `tenant_id` is not
protected.

Migrations are forward-only and immutable once applied: add a new file, never
edit an old one.
