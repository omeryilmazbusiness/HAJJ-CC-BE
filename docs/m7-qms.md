# M7 — QMS Issues (shared module)

QMS and Issue are **the same thing**: one `qms_issues` module.

## Who can open

### Staff

Anyone with `qms.issue.create` (Amir, Camp Manager, QMS Inspector, Region Supervisor, …):
take photo(s) via M6 media upload → `POST /api/v1/qms/issues`.

### Public (no account)

Anyone who scans an **active, reportable** QR:

1. `GET /q/{token}` → `report.available=true` (+ upload/submit paths)
2. `POST /q/{token}/media/uploads` `{ content_type }` → presigned PUT (photo only)
3. Client PUTs bytes to object store
4. `POST /q/{token}/issues` `{ description, photos:[{object_key}] }`

No `X-Tenant`, no login. **Place and tenant come only from the QR token** (capability URL).
Sector-only posters are not reportable; region/camp/tent/asset are.

`source=qr_public`, `reported_by` null, `qr_label_id` set. Receipt omits staff recipient IDs.

Hardening: dedicated IP rate limit (`RATE_LIMIT_PUBLIC_REPORT_PER_MINUTE`, default 30),
photo key prefix check, max 3 photos, description required, revoke → reject.

## Routing (inbox)

For an issue on a tent/camp place:

1. **Manager** = Camp Manager(s) assigned to that camp (role `scope_type=camp`, level 40)
2. **Superior** = Region Supervisor(s) of that region (`scope_type=region`, level 30)

Both are stored on `qms_issue_recipients` and notified via outbox (`qms.issue.opened`).

## Status machine

`open` → `acknowledged` → `in_progress` → `resolved` → `closed`  
also `rejected` from `open` / `acknowledged`.

Managers with `qms.issue.manage` drive the machine; staff reporters read their own issues.
