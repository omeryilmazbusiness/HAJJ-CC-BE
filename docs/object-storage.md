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
  users/{user_id}/photo/{object_id}.jpg                   # profile photos, made by the API
  contractors/{contractor_id}/logo/{object_id}.png        # contractor logos, made by the API
    qr/labels/{label_id}.png                                # QR label PNGs
  exports/{yyyy}/{mm}/{job_id}/{filename}                 # generated reports

tenants/_layout/.../.keep   # empty markers so the file browser shows the tree
_readme.txt                 # human layout note at bucket root
```

Clients never invent `object_key`. Flow:

1. `POST /api/v1/media/uploads` → `{ object_key, upload_url, headers, expires_at }`
2. Client `PUT` bytes to `upload_url` (send `headers`, especially `Content-Type`)
3. Domain attach (e.g. `POST /api/v1/tasks/{id}/units/{unitId}/evidence` with that `object_key`)
4. View later via `POST /api/v1/media/downloads`

Profile photos are the exception: the client sends the picture itself to
`PUT /api/v1/me/photo` or `/api/v1/users/{id}/photo` (8 MB at most). The API
turns it upright, cuts the middle square, scales it to 512 px and writes a new
JPEG, so the place, the camera and anything hidden in the file are gone. The
photo before it is deleted. Links are in `photo_url` and last as long as the
other download links.

Logos of contractors go the same way through `PUT /api/v1/contractors/{id}/logo`.
The API cuts the empty border off and centres the mark on a square PNG of
512 px: on its own ground, or on white (a light mark on dark) when it has none.
The address is in `logo_url`.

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
endpoint (`t3.storageapi.dev`). The API sets this rule itself when it starts,
from `CORS_ALLOWED_ORIGINS`.
