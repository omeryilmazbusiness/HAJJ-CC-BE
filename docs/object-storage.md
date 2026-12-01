# Object storage (Railway Buckets)

Production media lives in a **private** S3-compatible Railway bucket
(`hajj-cc-media`, region `ams`). There is no public bucket: browsers upload
and download with short-lived presigned URLs issued by the API.

## What lives where

One bucket, tenant isolation by key prefix:

```text
tenants/{tenant_uuid}/
  work/evidence/{task_id}/{unit_id}/{evidence_id}.{ext}   # RTT photos / field docs
  media/photos/{yyyy}/{mm}/{object_id}.{ext}              # general photos
  media/documents/{yyyy}/{mm}/{object_id}.{ext}           # PDFs, scans, plans
  qr/labels/{label_id}.png                                # QR labels (M6+)
  exports/{yyyy}/{mm}/{job_id}/{filename}                 # generated reports

tenants/_layout/.../.keep   # empty markers so the file browser shows the tree
_readme.txt                 # human layout note at bucket root
```

Clients never invent `object_key`. Flow:

1. `POST /api/v1/media/uploads` → `{ object_key, upload_url, headers, expires_at }`
2. Client `PUT` bytes to `upload_url` (send `headers`, especially `Content-Type`)
3. Domain attach (e.g. `POST /api/v1/tasks/{id}/units/{unitId}/evidence` with that `object_key`)
4. View later via `POST /api/v1/media/downloads`

When the bucket is configured, evidence attach also `HeadObject`s the key and
refuses keys outside `tenants/{caller.tenant}/work/evidence/{task}/{unit}/…`.

## Railway wiring

Bucket display name: `hajj-cc-media`  
S3 API name: `hajj-cc-media-<hash>` (from Credentials / `BUCKET`)

On service `HAJJ-CC-BE` (variable references):

| Service variable | Bucket reference |
|---|---|
| `AWS_ENDPOINT_URL` | `${{hajj-cc-media.ENDPOINT}}` |
| `AWS_ACCESS_KEY_ID` | `${{hajj-cc-media.ACCESS_KEY_ID}}` |
| `AWS_SECRET_ACCESS_KEY` | `${{hajj-cc-media.SECRET_ACCESS_KEY}}` |
| `AWS_S3_BUCKET_NAME` | `${{hajj-cc-media.BUCKET}}` |
| `AWS_DEFAULT_REGION` | `${{hajj-cc-media.REGION}}` |
| `AWS_S3_URL_STYLE` | `virtual` |

`OBJECT_STORE_*` aliases are also accepted. Outside `APP_ENV=development` the
API refuses to start without a complete object-store config.

## Local / ops

```sh
# Print credentials into the shell (do not commit / paste into chat)
eval "$(railway bucket credentials -b hajj-cc-media)"
go run ./cmd/seedbucket
```

CORS for browser PUT must allow the front-end origin against the storage
endpoint (`t3.storageapi.dev`). Railway bucket CORS is configured in the
bucket settings when the web app goes live.
