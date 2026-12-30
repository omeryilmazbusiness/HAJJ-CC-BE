# Public QR report — security checklist & local verification

## Checklist

- [x] QR tokens are opaque high-entropy values (never sequential IDs)
- [x] REVOKED labels refuse session / upload / submit
- [x] STRICT labels require matching `strict_code`
- [x] Turnstile verified server-side before session issue
- [x] Session is single-use (`GETDEL`) and short-TTL
- [x] Upload intent rejects missing/invalid session
- [x] Submit without session returns `qms_session_required`
- [x] Photos go to `media/temp/` via pre-signed PUT only (legacy `/media/uploads` alias removed)
- [x] HeadObject enforces size (8 MiB) before staging
- [x] Worker decodes JPEG/PNG/WebP (pixel-capped) and re-encodes as JPEG (EXIF stripped) before `open`
- [x] Transient storage errors retry with backoff; partial promotions are cleaned up on failure
- [x] Worker sweeps abandoned `tenants/{tid}/media/temp/` objects older than 24h (hourly)
- [x] Redis limits apply for IP+QR and QR-global
- [ ] CORS allow-list includes only trusted web origins; `X-QR-Session` allowed (verify per deploy)
- [ ] Production has `REDIS_URL` + `TURNSTILE_SECRET` + `TURNSTILE_SITE_KEY` + object store env (enforced at boot)

## Local verification

```bash
# unit / contract
go test ./internal/platform/kv/... ./internal/qms/... ./internal/media/... ./api/... ./cmd/api/ -count=1

# with redis (optional)
redis-server --port 6379
export REDIS_URL=redis://127.0.0.1:6379/0
export APP_ENV=development   # allows Turnstile bypass

# flow (after ensuring a reportable QR token exists)
curl -s "$API/q/$TOKEN" | jq .report
curl -s -X POST "$API/q/$TOKEN/session" -H 'content-type: application/json' \
  -d '{"turnstile_token":"dev"}' | jq .
# use session_token as X-QR-Session for upload-intent + issues
```

Frontend contract: camera → convert HEIC to JPEG/WebP client-side → session → `upload-intent` → PUT → submit description + `object_key`.
