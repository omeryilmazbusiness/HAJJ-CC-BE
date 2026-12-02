# M10 — Announcements

Operational announcements with scope or direct recipient targeting and read-acknowledgement tracking.

## Capabilities
- **Draft & Publish lifecycle:** `draft` → `published` → `archived`. Published announcements are immutable.
- **Targeting:** `company`, `sector`, `region`, `camp`, or `direct` (`recipient_ids`). On publish, recipients are materialized into `announcement_recipients` for fast inbox queries and exact read-receipt counts.
- **Read Acknowledgement:** Recipients read their published feed (`GET /api/v1/announcements/feed`, optional `?unread=true`) and confirm via `POST /api/v1/announcements/{id}/acknowledge` (idempotent).
- **Publisher Tracking:** Publishers (`announcement.publish`) inspect `GET /api/v1/announcements/{id}/recipients` for total/acknowledged/pending counts and per-user timestamps.
- **Security & Events:** Tenant RLS on `announcements` and `announcement_recipients`; audit entries on create/publish/archive/acknowledge; `announcement.published` outbox event.
