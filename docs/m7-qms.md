# M7 — QMS Issues (shared module)

QMS and Issue are **the same thing**: one `qms_issues` module.

## Staff intake

Anyone with `qms.issue.create`: M6 media upload → `POST /api/v1/qms/issues` → status `open`, classification `manual`.

## Ready issues

`qms_ready_issues` holds the likely problems of each kind of thing in a tent, so that a scan needs one tap.
`POST /api/v1/qms/ready-issues` needs `qms.issue.manage` company-wide; every signed-in user can read them.
`PUT` and `DELETE` on `/api/v1/qms/ready-issues/{id}` change and remove one. The page behind a sticker reads them with
`GET /q/{token}/ready-issues`, and a report with `ready_issue_id` needs no photo and is `open` at once. The person can take it back
with `DELETE /q/{token}/issues/{id}` for two minutes, as long as nobody has started on it.

## Public QR intake (hardened)

No account. Token is the capability. Status machine for public creates starts at
`pending_verification` until the worker verifies and promotes the media.

```
GET  /q/{token}                  → place + report.available + access_status
POST /q/{token}/session          → Turnstile (+ STRICT code) → one-time session
POST /q/{token}/upload-intent    → short TTL pre-signed PUT → media/temp/...
     (client PUT bytes to object store)
POST /q/{token}/issues           → consume session → pending_verification
worker                           → magic bytes + full decode (JPEG/PNG/WebP) + JPEG re-encode (EXIF gone) → open + outbox
```

### ACCESS status

| Status | Meaning |
|--------|---------|
| `active` | Normal anonymous intake |
| `strict` | Also requires `strict_code` on session |
| `revoked` | `revoked_at` set — reject |

### Image & retry policy

- Accepted formats for promotion: **JPEG, PNG, WebP** (up to 40M pixels, 8 MiB max), at most three.
- One short video: **MP4, QuickTime, WebM** (60 MiB max). Its first bytes are checked and it is kept as it is, so what a phone writes into
  the file, such as the place, stays in it.
- **HEIC** is not decoded server-side; the client must convert HEIC to JPEG or WebP before uploading.
- Promotion writes permanent keys first, commits the database transaction, and only then deletes quarantine objects. Any failure before commit cleans up partially promoted permanent keys.
- Permanent media failures (not an image, corrupt, oversized, missing) reject the report and discard quarantine objects.
- Transient storage errors (e.g. S3 503) retry with exponential backoff (30s doubling, capped at 10m, max 10 attempts) without rejecting the report or deleting quarantine objects.
- Abandoned quarantine uploads under `tenants/{tid}/media/temp/` are swept automatically by `cmd/worker` once per hour (objects older than 24h are deleted).

### Security defaults

- Opaque QR token (not DB id)
- One-time Redis (or in-process) session via `GETDEL` — second submit fails
- HttpOnly `SameSite=Strict` cookie `qr_session` + `X-QR-Session` header
- Cloudflare Turnstile server verify (`TURNSTILE_SECRET`; bypass only in development). When Cloudflare itself cannot be reached after two tries, the report passes with a warning in the log: a camp must be able to report smoke during an outage, and the limits below still hold
- Photos never multipart through the API — pre-signed PUT only
- Quarantine prefix `tenants/{tid}/media/temp/{session}/{id}.ext` (auto-swept after 24h by worker)
- HeadObject size gate (8 MiB) before staging
- Redis multi-dim limits: `IP+qr_token` and global `qr_token` / minute
- A report with three photos and a video makes six calls, and a camp shares one address: keep the limits well above that
- Edge IP limit still applies (`RATE_LIMIT_PUBLIC_REPORT_PER_MINUTE`)

### Env

| Var | Default | Notes |
|-----|---------|-------|
| `REDIS_URL` | (memory in dev) | **Required outside development** |
| `TURNSTILE_SECRET` | bypass in dev | Secret key of the Cloudflare Turnstile widget. **Required outside development** |
| `TURNSTILE_SITE_KEY` | - | Public key of the same widget; the scan page gets it with the label. Set both or neither: with one only the API does not start |
| `TURNSTILE_VERIFY_URL` | Cloudflare | Only for automated checks |
| `PUBLIC_QR_SESSION_TTL` | `8m` | Session lifetime |
| `PUBLIC_QR_UPLOAD_TTL` | `90s` | Presign lifetime |
| `RATE_LIMIT_PUBLIC_IPQR_PER_MINUTE` | `40` | Per IP+QR |
| `RATE_LIMIT_PUBLIC_QR_GLOBAL_PER_MINUTE` | `120` | Per QR |

## Routing (inbox)

After promotion to `open`:

1. Camp managers (scope camp, level 40)
2. Region supervisors (scope region, level 30)

Outbox: `qms.issue.opened` (only after verification).

## Manual classification

Opened issues enter `classification_state=manual`. A manager (or issue recipient) sets category and triage severity via `POST /api/v1/qms/issues/{id}/classification` (`reviewed`). Every decision appends to `qms_issue_classifications` (`GET /api/v1/qms/issues/{id}/classifications`). Lowering a `critical` severity requires a non-empty `note` and is flagged in the audit log.

## Status machine

Public: `pending_verification` → `open` → …  
Staff: `open` → `acknowledged` → `in_progress` → `resolved` → `closed`  
also `blocked` and `rejected` (including failed verification).

- `submit` (camp manager): work is done, with 1 to 3 photos and at most one video → `resolved`, which people see as "In review".
- `approve` (GPM): → `closed`. `return` (GPM, with an explanation): → `in_progress`.
- `block` (with a reason): cannot be solved here → `blocked`, waits for the next level in `held_by`:
  region supervisor, sector GM, GPM. A level that nobody holds at the place is left out.
  Each of them can `return` it with a solution or `block` it once more.
- Whoever holds `qms.issue.manage` on the whole company counts as the GPM.

Every step is a row in `qms_issue_log` (append only) and in the audit log. Pictures carry the number of the
submission they belong to; 0 is the report itself. Issues have a `number` per company for people to say.
