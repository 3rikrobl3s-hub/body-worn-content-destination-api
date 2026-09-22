# Watchfloor

Headquarters triage for a private security dispatch floor. Axis cameras keep continuous video on their own SD cards and run Object Analytics on the camera. Watchfloor ranks the detections. It does not suppress them, and it does not put an NVR, gateway, or GPU at the site.

## Run the floor console

```sh
go run ./cmd/watchfloor -demo
```

Open http://127.0.0.1:8088 and sign in as Floor supervisor, Harbor dispatcher, or Metro dispatcher.

`-demo` loads two client tenants plus an 80-camera cellular yard, and it uses a deterministic stand-in ranker so the console can be exercised without a vision model. The banner on the floor says so. Production leaves the ranker off unless a model is configured:

```sh
WATCHFLOOR_REASONER=vlm \
WATCHFLOOR_VLM_ENDPOINT=https://example-model.internal \
WATCHFLOOR_VLM_API_KEY=... \
WATCHFLOOR_ADMIN_TOKEN=... \
go run ./cmd/watchfloor
```

`WATCHFLOOR_REASONER=off` still accepts events. They reach the queue as unranked.

## What dispatchers see

- A severity-sorted queue. Order is critical, high, unranked, medium, low, info. Each row opens the working clip and one sentence about what was observed.
- Low model confidence raises severity (one step below 0.60, and at least high below 0.35). It never lowers it. An unusable model response leaves the alert unranked.
- A live wall of low-resolution tiles. Full resolution is requested per camera. Tiles that do not fit the site uplink stay on the wall as paused, with the reason. They are not dropped.
- Acknowledge, dispatch, and close are human actions. Closed alerts leave the active queue and stay in `?scope=all`.

## Bandwidth

Planned use is 70% of a site's configured average. A quarter of that plan is reserved for short clip pulls. The rest is the live wall, at 160 kbps per low-resolution tile and 2.5 Mbps for an inspect stream. One pull is shared by every dispatcher watching the same camera.

A 20 Mbps cellular site therefore plans on 14 Mbps: about 10.5 Mbps of live video (65 tiles) and 3.5 Mbps for one clip. Eighty tiles on that site pause the newest ones. Point-to-point sites at 100 Mbps carry the wall without pausing.

The clip is 5 seconds before the event through 10 seconds after. Exports longer than 20 seconds are rejected. The SD card remains the system of record.

## How a camera connects

There is no site appliance.

- Addressable links (point-to-point, or cellular on a private APN): the camera POSTs Object Analytics events to `/api/v1/ingest/object-analytics` with the tenant ingest token. Headquarters pulls the short SD export and, when a dispatcher opens the wall, the low-resolution substream.
- Outbound-only cellular: the camera POSTs the event and uploads the short clip to `/api/v1/ingest/clip` (`X-Camera-Serial`, optional `X-Occurred-At`). Headquarters cannot open a connection into a CGNAT address.

An inactive Object Analytics edge (`active: false`) is a clear, not a detection. Every active detection becomes an alert, including an unknown serial, which is filed unassigned and left unranked.

## Admin

`Authorization: Bearer $WATCHFLOOR_ADMIN_TOKEN` (default `dev-admin`):

- `POST /api/v1/admin/tenants`
- `POST /api/v1/admin/sites`
- `POST /api/v1/admin/cameras`
- `POST /api/v1/admin/patterns`
- `POST /api/v1/admin/dispatchers`
- `POST /api/v1/admin/ingest-keys`
