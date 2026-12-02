# M8 — Issue Classification (manual)

AI classification is deferred to the end of the roadmap. M8 currently delivers
the complete **human classification** workflow so operations can categorize,
re-prioritize, filter, and audit every issue right now.

## State machine

| State | Meaning |
|---|---|
| `none` | Public QR report still in `pending_verification` (not open yet) |
| `manual` | Open issue waiting for a person to classify it |
| `reviewed` | A person has set the category and triage severity |

- Staff issues (`POST /api/v1/qms/issues`) start in `manual`.
- Public QR issues start in `none` and move to `manual` as soon as the worker verifies and opens them.
- `pending_verification` and `rejected` issues cannot be classified (`qms_issue_not_classifiable`).

## Vocabulary

- **Categories (9):** `structure`, `hvac`, `electrical`, `plumbing`, `lighting`, `furnishing`, `cleanliness`, `safety`, `other` (the first six match `tent_components` so classified issues can route to contractors later).
- **Severities (4):** `low`, `normal`, `high`, `critical`.
- The reporter's original `severity` is preserved; the triaged severity is exposed as `effective_severity`.

## Endpoints

| Method & Path | Permission | Purpose |
|---|---|---|
| `POST /api/v1/qms/issues/{id}/classification` | `qms.issue.manage` (in scope) or issue recipient | Set category, severity, and optional note |
| `GET /api/v1/qms/issues/{id}/classifications` | Readable issue | Append-only classification history (oldest first) |
| `GET /api/v1/qms/issues?classification=manual&category=hvac` | Auth | Filter issues by classification state and/or category |
| `GET /api/v1/qms/issues/inbox?classification=manual&category=hvac` | Auth | Filter routed inbox by classification state and/or category |

## Guardrails

- **Lowering `critical`:** Reducing an issue whose `effective_severity` is `critical` requires a non-empty `note` (`qms_classification_note_required`) and flags `critical_lowered: true` in the audit log.
- **Append-only history:** `qms_issue_classifications` grants only `SELECT` and `INSERT` to the API role (`hajjcc_app`). Reclassifying appends a new row; past decisions cannot be edited or deleted.
- **Events & Audit:** Every classification emits `qms.issue.classified` to `outbox_events` and writes `qms_issue.classified` to `audit_log`.
