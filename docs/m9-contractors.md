# M9 — Contractor Profiles & Portal

Builds on top of the thin `contractors` directory from M3/M7 (`internal/topology`)
as a dedicated hexagonal module (`internal/contractor`).

## Capabilities

1. **Extended Profile (`contractor_profiles`)**
   - `GET /api/v1/contractors/{id}/profile`
   - `PUT /api/v1/contractors/{id}/profile` (company-wide `topology.manage`)
   - Stores legal name, commercial registration (`registration_no`), tax ID, contact details, address, and notes.

2. **Contracts (`contractor_contracts`)**
   - `GET / POST /api/v1/contractors/{id}/contracts`
   - `PATCH / DELETE /api/v1/contractors/{id}/contracts/{contractId}`
   - Statuses: `draft`, `active`, `expired`, `terminated`. Enforces `ends_on >= starts_on`, unique `contract_no` per contractor, non-negative value, optional `season_id`.

3. **Compliance Documents (`contractor_documents`)**
   - `GET / POST /api/v1/contractors/{id}/documents`
   - `DELETE /api/v1/contractors/{id}/documents/{docId}`
   - Kinds: `commercial_registration`, `insurance`, `license`, `contract_pdf`, `safety_cert`, `other`.
   - Files are uploaded via M6 (`POST /api/v1/media/uploads`) and verified against the tenant bucket before saving. Supports optional `expires_on` tracking.

4. **Portfolio & KPIs**
   - `GET /api/v1/contractors/{id}/portfolio` — every tent and component (`tent_components`) assigned to the contractor with handover status.
   - `GET /api/v1/contractors/{id}/kpi` — assigned tents/components, active contracts, documents expiring within 30 days, total/open/resolved/critical-open QMS issues, and average resolution hours.

5. **Contractor Portal (`contractor_members`)**
   - Management binds portal users (`Contractor Admin`) via `GET / POST / DELETE /api/v1/contractors/{id}/members`.
   - `GET /api/v1/contractor-portal/me` (`contractor.self.read`) — returns the caller's linked contractor(s) with profile and KPIs.
   - `GET /api/v1/contractor-portal/{contractorId}/issues` — lists verified QMS issues on tents assigned to that contractor.
   - Every table is tenant-owned with forced PostgreSQL RLS (`migrations/0018_contractor_profiles.sql`).
