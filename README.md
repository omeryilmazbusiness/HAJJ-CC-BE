# Hajj-cc-be

Multi-tenant backend for the Hajj camp operations platform. Go, PostgreSQL.

Analysis, module roadmap and architecture decisions: [docs/backend-analysis.md](docs/backend-analysis.md).

## Run locally

Requires Go 1.26+ and PostgreSQL 16 (Docker, or your own server with
`scripts/dev-roles.sql` applied).

```sh
cp .env.example .env      # then set the two keys, each with: openssl rand -hex 32
                          #   PLATFORM_API_KEY  control plane
                          #   AUTH_SIGNING_KEY  access tokens
make db-up
make migrate
make run                  # http://localhost:8090
```

The API is described in [api/openapi.yaml](api/openapi.yaml), which the running
server also serves at `/openapi.yaml`. A test keeps it in step with the routes
and error codes in the code.

```sh
# Provision a tenant and its first administrator (control plane).
# The response shows the administrator's temporary password, once.
curl -H "Authorization: Bearer $PLATFORM_API_KEY" \
     -d '{"slug":"peken","name":"Peken","default_locale":"tr","timezone":"Asia/Riyadh",
          "admin":{"full_name":"Aisha Admin","email":"aisha@peken.example"}}' \
     localhost:8090/platform/v1/tenants

# Sign in as that administrator (tenant plane). Until the temporary password
# is replaced, the token only opens /me, the password change and sign-out.
curl -H "X-Tenant: peken" \
     -d '{"identifier":"aisha@peken.example","password":"<temporary password>"}' \
     localhost:8090/api/v1/auth/login

curl -H "X-Tenant: peken" -H "Authorization: Bearer $ACCESS_TOKEN" \
     -d '{"current_password":"<temporary password>","new_password":"<your own>"}' \
     localhost:8090/api/v1/auth/password/change

curl -H "X-Tenant: peken" -H "Authorization: Bearer $ACCESS_TOKEN" localhost:8090/api/v1/me
```

## Configuration

Everything is configured through the environment; [.env.example](.env.example)
lists every variable with its default. What needs a decision per deployment:

| Variable | Why it matters |
|---|---|
| `AUTH_SIGNING_KEY` | Required. Rotate by moving the old value to `AUTH_SIGNING_KEY_PREVIOUS` for one `AUTH_ACCESS_TTL`. |
| `PLATFORM_API_KEY` | Empty leaves the control plane unmounted. |
| `CORS_ALLOWED_ORIGINS` | Empty allows no browser origin. |
| `TRUSTED_PROXIES` | Behind a load balancer, list it: rate limits and the audit log use the client address. |
| `PASSWORD_RESET_DELIVERY` | Empty turns self-service reset off. `email` mails a link with the `GMAIL_*` account. `log` is for development only and refused elsewhere. |
| `APP_BASE_URL` | Address of the web app, for mailed links and company sign-in. Empty: `QR_PUBLIC_BASE_URL`. |
| `SECRETS_KEY` | Encrypts what companies enter for company sign-in, which is off without it. See [docs/sign-in.md](docs/sign-in.md). |
| `SUPPORT_EMAIL_TO`, `GMAIL_*` | Inbox and sending Google account of Settings > Support. Without them messages are refused. |
| `WEATHER_CONTACT` | Website or mail address sent to the weather service, as its terms ask. Empty shows no temperature. |
| `AWS_S3_*` / `OBJECT_STORE_*` | Private Railway bucket. Required outside development. See [docs/object-storage.md](docs/object-storage.md). |

Rate limits are kept in the process: with several API instances each one
counts on its own, so the effective limit is the configured one times the
number of instances.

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

## Adding a route

Register it with a `"METHOD /path"` pattern and describe it in
`api/openapi.yaml`; `api/api_test.go` fails until both agree. Tenant-plane
routes go behind `Guards.Tenant` and `Guards.Authenticated`, plus
`httpx.RequirePermission` for what the caller must be allowed to do. Code asks
for permissions (`internal/shared/authz`), never for role names: roles are each
tenant's own data.

Changes worth knowing about later are written to the audit log through
`audit.Recorder`, inside the transaction that makes them.

After Identity & Access, the tenant plane also exposes the organization tree
(`/api/v1/seasons`, `/sectors`, `/regions`, `/camps`, `/tents`), the thin
contractor directory (`/api/v1/contractors`), work management
(`/api/v1/tasks`, `/api/v1/sla-profiles`) with the three operational programs
(Cahiziye import, Imtithal checklists, Quality & Quantity tasks), media
presign (`/api/v1/media/uploads`, `/api/v1/media/downloads`), and
delegated staffing (`/api/v1/users`). Reads are narrowed to the caller's
scope; writes need `season.manage`, `topology.manage`, `task.*` /
`program.import` / `sla.manage` / `media.upload`, or `user.provision.child`.
The SLA/outbox worker is `go run ./cmd/worker`.
