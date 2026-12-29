# M6 QR — product rules

## Decision (firm)

QR is a **location-aware identity sticker**, not a decoration for every tree node.

| Subject | Auto-issue? | Purpose | Encodes location? |
|---------|-------------|---------|-------------------|
| **Sector** | No | Rare wayfinding poster (`sector_ops`) | Yes (sector only) |
| **Region** | No | Rare wayfinding poster (`region_ops`) | Yes (sector+region) |
| **Camp** | On demand (`ensure`) | Gate / ops HQ (`camp_ops`) | Yes (`ARF-IRQ-C01`) |
| **Tent** | On demand (`ensure`) | Entry (`tent_entry`) always; sofa (`tent_sofa`) only for private pilgrim tents | Yes (`ARF-IRQ-C01-T010`) |
| **Site asset** (AC, panel, …) | On create | Equipment tag (`asset`) | Yes (`ARF-IRQ-C01-T010/AC-01`) |

**Not every region/camp/tent gets a QR automatically at create.**  
Ops calls `ensure` when labels should be printed. Assets get a QR when the asset row is created.

### Place vs contractor component vs asset

- **Place** (sector…tent): where people and work happen.
- **`tent_components`**: contractor *package* (who owns HVAC as a trade) — **no per-unit QR**.
- **`site_assets`**: individual equipment (AC-01, AC-02) inside a tent — **each has a QR** and a resolvable place code.

Example scan payload resolves to:

> Arafat → Iraq → Camp 1 → Tent 1 → AC-01  
> code `ARF-IRQ-C01-T010/AC-01`

## Scan contract

QR image encodes `{QR_PUBLIC_BASE_URL}/q/{token}` (or bare token if base URL empty).  
`GET /q/{token}` needs **no** `X-Tenant`: token is globally unique; lookup uses a SECURITY DEFINER peek, then tenant scope. QR PNGs encode `{QR_PUBLIC_BASE_URL}/q/{token}`.

When `report.available` is true, the same token unlocks anonymous QMS intake:
`POST /q/{token}/session` → `POST /q/{token}/upload-intent` → `POST /q/{token}/issues` (see `docs/m7-qms.md`).

## SOLID

- Domain: label/asset rules and code composition (pure).
- App: issue / ensure / revoke / resolve; ports for store, places, PNG, object store.
- Adapters: Postgres, HTTP, `go-qrcode` PNG, S3 put for label image.
- Composition root wires topology snapshots into media without media importing topology adapters.

When a sector, region, camp or tent is deleted, the database revokes its label (`migrations/0025`). Things in a tent take their labels with them.
