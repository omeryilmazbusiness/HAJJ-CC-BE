# M7 — QMS Issues (shared module)

QMS and Issue are **the same thing**: one `qms_issues` module.

## Who can open

Anyone with `qms.issue.create` (Amir, Camp Manager, QMS Inspector, Region Supervisor, …):
take photo(s) via M6 media upload → `POST /api/v1/qms/issues`.

## Routing (inbox)

For an issue on a tent/camp place:

1. **Manager** = Camp Manager(s) assigned to that camp (role `scope_type=camp`, level 40)
2. **Superior** = Region Supervisor(s) of that region (`scope_type=region`, level 30)

Both are stored on `qms_issue_recipients` and notified via outbox (`qms.issue.opened`).

## Status machine

`open` → `acknowledged` → `in_progress` → `resolved` → `closed`  
also `rejected` from `open` / `acknowledged`.

Managers with `qms.issue.manage` drive the machine; reporters read their own issues.
