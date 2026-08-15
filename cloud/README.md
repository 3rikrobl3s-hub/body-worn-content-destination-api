# Video intelligence cloud catalog

Headless catalog and ingest job pipeline for completed body-worn recordings.
This is Phase 2: Postgres catalog, durable jobs, object verification, media
prep, and TwelveLabs indexing. There is no web GUI, billing, or white-label
layer.

The Swift edge agent (Phase 1) stays the ingest buffer. Cloud work starts only
when a recording is **complete**, never on individual object PUTs.

## Run locally

```sh
cd cloud
docker compose up --build
```

That starts Postgres, MinIO, and the catalog API+worker on `:8080`.

```sh
# health
curl -s localhost:8080/health

# create a tenant
TENANT=$(curl -s -X POST localhost:8080/v1/tenants \
  -H 'Authorization: Bearer dev-api-token' \
  -H 'Content-Type: application/json' \
  -d '{"slug":"acme","name":"Acme"}')
echo "$TENANT"
```

Tests (no Docker required):

```sh
cd cloud
go test ./...
```

## Environment

| Variable | Required | Description |
|---|---|---|
| `DATABASE_URL` | yes | Postgres DSN |
| `API_TOKEN` | yes (API) | Bearer token for catalog routes |
| `INGEST_TOKEN` | no | Bearer token for the complete-recording webhook (falls back to `API_TOKEN`) |
| `HTTP_ADDR` | no | Listen address (`:8080`) |
| `WORKER_ENABLED` | no | Run the in-process worker (`true`) |
| `S3_BUCKET` | for media steps | S3-compatible bucket |
| `S3_ENDPOINT` | MinIO/dev | e.g. `http://minio:9000` |
| `S3_REGION` | no | Default `us-east-1` |
| `S3_ACCESS_KEY_ID` / `S3_SECRET_ACCESS_KEY` | via env | Never commit these |
| `S3_PREFIX` | no | Optional global prefix; tenant keys still use `tenants/{tenant_id}/` |
| `S3_USE_PATH_STYLE` | no | `true` for MinIO |
| `TWELVELABS_API_KEY` | no | When unset, indexing is `skipped / not configured` |
| `TWELVELABS_BASE_URL` | no | Default `https://api.twelvelabs.io/v1.3` |
| `TWELVELABS_INDEX_ID` | no | Reuse an existing index; otherwise one is created |
| `FFMPEG_BIN` / `FFPROBE_BIN` | no | Defaults `ffmpeg` / `ffprobe` |

See `.env.example`. Secrets belong in the environment, not in git.

Object keys written by the catalog use a per-tenant prefix:

```
[S3_PREFIX/]tenants/{tenant_id}/derived/{recording_id}/clip.mp4
[S3_PREFIX/]tenants/{tenant_id}/derived/{recording_id}/thumb.jpg
```

Inbound keys from the edge agent are stored as given (the agent already
offloads under its own prefix).

## Agent → cloud complete-marker contract

Phase 1 already writes a zero-byte `complete` file when container metadata
`Status` becomes `Complete`, and enqueues a local ingest/offload job. **Do not**
notify cloud on each Swift object PUT.

After the recording is complete (and after S3 offload, if enabled), the edge
agent should POST once:

```
POST /v1/ingest/complete-recording
Authorization: Bearer <INGEST_TOKEN>
Content-Type: application/json
X-Tenant-ID: <optional if tenant_id is in the body>
```

```json
{
  "event": "recording.complete",
  "tenant_id": "11111111-1111-1111-1111-111111111111",
  "site": "Downtown",
  "device": "W800SERIAL",
  "container_id": "<UserID>_<BWCSerialNumber>_<TriggerOnTime>",
  "objects": [
    {
      "key": "optional-prefix/<container_id>/20240101T120000Z_1234.mkv",
      "checksum": "md5-hex-or-etag",
      "size_bytes": 123456,
      "kind": "clip"
    },
    {
      "key": "optional-prefix/<container_id>/complete",
      "kind": "complete"
    }
  ],
  "metadata": {
    "user_id": "<UserID>",
    "bwc_serial_number": "W800SERIAL",
    "container_type": "mkv",
    "bwc_model": "W800"
  }
}
```

| Field | Required | Notes |
|---|---|---|
| `event` | no | Must be `recording.complete` when present |
| `tenant_id` | yes | Catalog tenant UUID (`X-Tenant-ID` is an alternative) |
| `site` | recommended | Upserted as `sites.external_id` |
| `device` | recommended | Camera serial; upserted as `devices.serial_number` |
| `container_id` | yes | Swift recording container name (idempotency key with tenant) |
| `objects[].key` | yes per object | Object-store key the cloud will `HEAD` |
| `objects[].checksum` | recommended | Compared to the store ETag/MD5 when both are present |
| `objects[].kind` | no | Inferred from the filename (`clip`, `key`, `bookmark`, `gnss`, `complete`) |

The webhook is **idempotent** on `(tenant_id, container_id)`. A retry returns
the existing recording and job.

Sample (after `docker compose up` and creating a tenant):

```sh
TENANT_ID=<uuid-from-create-tenant>
curl -s -X POST localhost:8080/v1/ingest/complete-recording \
  -H 'Authorization: Bearer dev-ingest-token' \
  -H 'Content-Type: application/json' \
  -d "{
    \"event\": \"recording.complete\",
    \"tenant_id\": \"$TENANT_ID\",
    \"site\": \"Downtown\",
    \"device\": \"W800SERIAL\",
    \"container_id\": \"user_W800SERIAL_20240101T120000Z\",
    \"objects\": [
      {\"key\": \"demo/user_W800SERIAL_20240101T120000Z/clip.mkv\", \"checksum\": \"\", \"kind\": \"clip\"}
    ]
  }"

curl -s -H 'Authorization: Bearer dev-api-token' \
  localhost:8080/v1/tenants/$TENANT_ID/jobs
```

The response includes the `ingest_jobs` row. Incomplete or failed steps stay
visible on `GET /v1/tenants/{id}/jobs/{job_id}`.

Phase 1 does not POST this yet. Wire the hook after the local complete-marker
job finishes offload (or immediately in local-only mode, using the keys the
agent will upload).

## Job pipeline

Durable, DB-backed queue (`ingest_jobs` + `ingest_job_steps`). Claim uses
`FOR UPDATE SKIP LOCKED`. In-flight jobs with a stale lock return to
`retrying` after process restart.

Order for each completed recording:

1. `verify_objects` — `HEAD` each object; compare size/checksum when provided
2. `ffprobe` — validate a video stream
3. `remux` — remux to MP4 when the source is not already MP4 (skipped if MP4)
4. `thumbnail` — extract a JPEG
5. `twelvelabs_index` — Marengo index + Pegasus summary

TwelveLabs calls (only when `TWELVELABS_API_KEY` is set), against the current
v1.3 HTTP API — not invented endpoints:

- `POST /indexes` — create an index with `marengo3.0` (search) and `pegasus1.2` (analysis)
- `POST /assets` — `method=url` multipart upload
- `GET /assets/{id}` — poll until `ready`
- `POST /indexes/{index-id}/indexed-assets` — Marengo indexing
- `GET /indexes/{index-id}/indexed-assets/{id}` — poll until `ready`
- `POST /analyze/tasks` — Pegasus analysis/summary (`model_name=pegasus1.2`)
- `GET /analyze/tasks/{task_id}` — poll until `ready`

IDs are stored in `external_ids` (`provider=twelvelabs`). If the API key is
missing, the step status is `skipped` with detail `skipped / not configured`.

## HTTP API

All `/v1/*` routes require `Authorization: Bearer <token>`. Health is open.

| Method | Path | Purpose |
|---|---|---|
| `POST` | `/v1/tenants` | Create tenant |
| `GET` | `/v1/tenants/{tenantID}` | Get tenant |
| `POST` | `/v1/tenants/{tenantID}/sites` | Create site |
| `GET` | `/v1/tenants/{tenantID}/sites` | List sites |
| `GET` | `/v1/tenants/{tenantID}/sites/{id}` | Get site |
| `POST` | `/v1/tenants/{tenantID}/devices` | Create device |
| `GET` | `/v1/tenants/{tenantID}/devices` | List devices |
| `GET` | `/v1/tenants/{tenantID}/devices/{id}` | Get device |
| `POST` | `/v1/ingest/complete-recording` | Complete-marker ingest |
| `GET` | `/v1/tenants/{tenantID}/recordings` | List recordings |
| `GET` | `/v1/tenants/{tenantID}/recordings/{id}` | Recording + objects + external IDs |
| `GET` | `/v1/tenants/{tenantID}/jobs` | List ingest jobs |
| `GET` | `/v1/tenants/{tenantID}/jobs/{id}` | Job + step statuses |

## Schema

Every row has `tenant_id`. Catalog tables: `tenants`, `sites`, `devices`,
`recordings`, `recording_objects`, `ingest_jobs`, `ingest_job_steps`,
`external_ids`. Migrations live in `migrations/` and run on process start.
JSON sidecars are not the database.
