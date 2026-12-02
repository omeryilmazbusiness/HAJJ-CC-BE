# M11 — Pilgrim Experience

Passwordless QR-bound pilgrim sessions (`sofa_session_token`), multilingual camp/company guides, and pilgrim service requests.

## Capabilities
- **Sofa Session (`POST /pilgrim/v1/sessions`):** Exchanges a `tent_sofa` or `tent_entry` QR token for a 24h opaque `sofa_session_token` (stored as SHA-256 hash; resolved via `SECURITY DEFINER` `resolve_pilgrim_session` without exposing tenant headers).
- **Guides (`GET /pilgrim/v1/guides` + `/api/v1/pilgrim/guides`):** Multilingual (`ar`, `en`, `tr`, etc.) informational cards scoped to company-wide or a specific camp.
- **Service Requests (`POST/GET /pilgrim/v1/requests` + `/api/v1/pilgrim/requests`):** Pilgrims submit requests (`water`, `blanket`, `cleaning`, `medical`, `accessibility`, `maintenance`, `other`) and track status; staff in scope start, fulfill, or cancel them.
- **Security & Events:** Tenant RLS on all three tables, hashed session tokens, audit trail, and `pilgrim.request.created` outbox event.
