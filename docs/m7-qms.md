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
GET  /q/{token}/challenge        → proof of work to solve, harder under load
POST /q/{token}/session          → proof (+ STRICT code) → one-time session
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
- Abandoned quarantine uploads under `tenants/{tid}/media/temp/` are swept automatically by `cmd/worker` every ten minutes (objects older than 24h are deleted).

### Security defaults

- Opaque QR token (not DB id)
- One-time Redis (or in-process) session via `GETDEL` — second submit fails
- HttpOnly `SameSite=Strict` cookie `qr_session` + `X-QR-Session` header
- Proof of work before each session (`internal/platform/pow`): no outside service and nothing to configure, its key comes from `AUTH_SIGNING_KEY`. A phone solves it unnoticed ahead of time; above 10 challenges a minute for a label or 60 for an address the work doubles, four times at most. It makes sending in bulk expensive and keeps out programs that do not run the page; it does not prove that a person is there, so the limits below stay
- Photos never multipart through the API — pre-signed PUT only
- Quarantine prefix `tenants/{tid}/media/temp/{session}/{id}.ext` (auto-swept after 24h by worker)
- The size of the file is part of the signature of the upload link, and a session gets three links for photos and one for a video
- HeadObject size gate (8 MiB) before staging
- Redis multi-dim limits: `IP+qr_token` and global `qr_token` / minute. The global one counts sessions only, after their proof of work, and above it refuses only addresses that have sent much with that sticker themselves: nobody can lock a sticker for others
- An IPv6 client counts as its /64
- One open issue for each sticker of a tent or thing and ready issue: further reports are counted in `report_count` (`qms_issue_reports` keeps their ids, nothing about people)
- Above the hourly cap of a camp or company a new report is `suspicious`: left out of all lists unless asked for, and decided in bulk with `POST /api/v1/qms/issues/screen`. A critical one never waits
- Alarms by mail to `SUPPORT_EMAIL_TO`, once an hour each: many reports, suspicious reports waiting, late photo checks, growing quarantine (`cmd/worker/watch.go`), many refused requests (`cmd/api/alarms.go`)
- A report with three photos and a video makes six calls, and a camp shares one address: keep the limits well above that
- Edge IP limit still applies (`RATE_LIMIT_PUBLIC_REPORT_PER_MINUTE`)

### Env

| Var | Default | Notes |
|-----|---------|-------|
| `REDIS_URL` | (memory in dev) | **Required outside development** |
| `PUBLIC_QR_SESSION_TTL` | `8m` | Session lifetime |
| `PUBLIC_QR_UPLOAD_TTL` | `90s` | Presign lifetime |
| `RATE_LIMIT_PUBLIC_IPQR_PER_MINUTE` | `40` | Per IP+QR |
| `RATE_LIMIT_PUBLIC_QR_GLOBAL_PER_MINUTE` | `120` | Sessions per QR |
| `RATE_LIMIT_PUBLIC_REPORT_PER_MINUTE` | `600` | Per IP; a mobile network puts many phones behind one |
| `PUBLIC_REPORTS_PER_CAMP_HOUR` | `100` | New problems, then `suspicious`; 0 is no cap |
| `PUBLIC_REPORTS_PER_COMPANY_HOUR` | `1000` | The same for the company |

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
- Staff report with `POST /api/v1/qms/issues` and may name the thing in `item` (`ac_unit`, `water_point`, …), as a QR report does.
- `approve` (GPM): → `closed`. `return` (GPM, with an explanation): → `in_progress`.
- `block` (with a reason): cannot be solved here → `blocked`, waits for the next level in `held_by`:
  region supervisor, sector GM, GPM. A level that nobody holds at the place is left out.
  Each of them can `return` it with a solution or `block` it once more.
- Whoever holds `qms.issue.manage` on the whole company counts as the GPM.

Every step is a row in `qms_issue_log` (append only) and in the audit log. Pictures carry the number of the
submission they belong to; 0 is the report itself. Issues have a `number` per company for people to say.

A person sees who is above them (name, phone, photo) with `GET /api/v1/me/superiors`, nearest first.
