# M7 — QMS Issues (shared module)

QMS and Issue are **the same thing**: one `qms_issues` module.

## Staff intake

Anyone with `qms.issue.create`: M6 media upload → `POST /api/v1/qms/issues` → status `open`.

## Public QR intake (hardened)

No account. Token is the capability. Status machine for public creates starts at
`pending_verification` until the worker scrubs media.

```
GET  /q/{token}                  → place + report.available + access_status
POST /q/{token}/session          → Turnstile (+ STRICT code) → one-time session
POST /q/{token}/upload-intent    → short TTL pre-signed PUT → media/temp/...
     (client PUT bytes to object store)
POST /q/{token}/issues           → consume session → pending_verification
worker                           → magic bytes + JPEG re-encode (EXIF gone) → open + outbox
```

### ACCESS status

| Status | Meaning |
|--------|---------|
| `active` | Normal anonymous intake |
| `strict` | Also requires `strict_code` on session |
| `revoked` | `revoked_at` set — reject |

### Security defaults

- Opaque QR token (not DB id)
- One-time Redis (or in-process) session via `GETDEL` — second submit fails
- HttpOnly `SameSite=Strict` cookie `qr_session` + `X-QR-Session` header
- Cloudflare Turnstile server verify (`TURNSTILE_SECRET`; bypass only in development)
- Photos never multipart through the API — pre-signed PUT only
- Quarantine prefix `tenants/{tid}/media/temp/...` (set bucket lifecycle ~1 day)
- HeadObject size gate (8 MiB) before staging
- Redis multi-dim limits: `IP+qr_token` and global `qr_token` / minute
- Edge IP limit still applies (`RATE_LIMIT_PUBLIC_REPORT_PER_MINUTE`)

### Env

| Var | Default | Notes |
|-----|---------|-------|
| `REDIS_URL` | (memory in dev) | **Required outside development** |
| `TURNSTILE_SECRET` | bypass in dev | **Required outside development** |
| `PUBLIC_QR_SESSION_TTL` | `8m` | Session lifetime |
| `PUBLIC_QR_UPLOAD_TTL` | `90s` | Presign lifetime |
| `RATE_LIMIT_PUBLIC_IPQR_PER_MINUTE` | `10` | Per IP+QR |
| `RATE_LIMIT_PUBLIC_QR_GLOBAL_PER_MINUTE` | `60` | Per QR |

## Routing (inbox)

After promotion to `open`:

1. Camp managers (scope camp, level 40)
2. Region supervisors (scope region, level 30)

Outbox: `qms.issue.opened` (only after verification).

## Status machine

Public: `pending_verification` → `open` → …  
Staff: `open` → `acknowledged` → `in_progress` → `resolved` → `closed`  
also `rejected` (including failed verification).
