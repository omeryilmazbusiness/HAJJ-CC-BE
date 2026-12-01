# Public QR report — security checklist & local verification

## Checklist

- [ ] QR tokens are opaque high-entropy values (never sequential IDs)
- [ ] REVOKED labels refuse session / upload / submit
- [ ] STRICT labels require matching `strict_code`
- [ ] Turnstile verified server-side before session issue
- [ ] Session is single-use (`GETDEL`) and short-TTL
- [ ] Upload intent rejects missing/invalid session
- [ ] Submit without session returns `qms_session_required`
- [ ] Photos go to `media/temp/` via pre-signed PUT only
- [ ] HeadObject enforces size before staging
- [ ] Worker re-encodes images (EXIF stripped) before `open`
- [ ] Bucket lifecycle expires `media/temp/`
- [ ] Redis limits apply for IP+QR and QR-global
- [ ] CORS allow-list includes only trusted web origins; `X-QR-Session` allowed
- [ ] Production has `REDIS_URL` + `TURNSTILE_SECRET`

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

Frontend contract: camera → compress JPEG/WebP client-side → session → upload-intent → PUT → submit description + `object_key`.
