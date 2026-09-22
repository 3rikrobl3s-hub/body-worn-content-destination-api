# ACAP ↔ HQ ingest (slice 1)

Status: locked. This slice is the camera connection path and the minimum on-prem companion that receives it. Ranking, the dispatch wall, and cross-camera history stay out.

## Constraints

- About 400 Axis cameras today, growing toward 100 sites. Mix of cellular (~20 Mbps typical) and point-to-point backhaul. Headquarters reaches cameras over VPN.
- No field NVR, gateway, or GPU. The only on-site software is a lean ACAP on the camera that already runs Object Analytics.
- Cameras record continuously to onboard SD. SD remains the system of record. HQ stores short working copies for triage.
- Object Analytics detections are never dropped. The ACAP does not assign severity and does not hide an event to catch up.
- Busy hour is about 10–50 events per minute across all cameras.
- Each clip is ~5s: 2s before the event and 3s after.
- Headquarters for this slice is on-prem. Durable store, fan-out, and later ranking live there.

## Architecture

The ACAP owns the connection. It subscribes locally to Object Analytics, pushes a normalized alert, exports the ~5s clip from SD, and uploads that clip. HQ does not VAPIX-pull clips.

One ACAP process (or a small supervised set) on the camera. One on-prem control plane:

1. Ingest accepts enroll, heartbeat, `alert.created`, `clip.ready`, and fault/tamper.
2. A durable store upserts every alert on `camera_id + local_alert_id`.
3. Listeners can subscribe to internal `alert.received` immediately and to `alert.clip_ready` when media lands.
4. If export or upload fails, the alert stays visible with `clip_status` `pending` then `failed`.

`alert.created` is published before clip upload starts. Dispatch never waits on video.

## ACAP scope

The ACAP owns:

- Recording. Continuous SD recording stays on. Export the ~5s window. Report SD fill, write errors, and retention. Export and upload are background work and must not stop recording.
- Stream profiles. A low-res mosaic profile for the 60–80 tile wall and a full-res detail profile for on-demand view. v1 registers VPN RTSP/VAPIX URLs only.
- Live connect. Register those endpoints on enroll and heartbeat. Answer `live.open` / `live.close`. Under congestion, detail is refused and mosaic stays preferred.
- Alerts. Subscribe to Object Analytics. Dedupe the same class and zone inside a 2s window (update the open local alert, do not spam a new id). Push the alert and the clip. Keep an on-camera queue until HQ acks. Mirror operator ack/close as local queue state only.
- Enrollment and identity. Site and camera id, per-camera client certificate, HQ endpoint. Break-glass local UI is only HQ URL plus a bootstrap token.
- Health. Temperature, SD, uplink RTT/loss, OA status, profile status, queue depth, last successful push.
- Bandwidth governor. At most one concurrent clip upload per camera (site policy may lower it). Refuse a new upload or a detail-live bump when the cap or the saturated flag is hit. Mosaic and `alert.created` stay allowed.
- Clock sanity. If camera time and the HQ reference differ by more than 5s, emit a fault and still send the alert with both the camera timestamp and the offset.
- OA zone sync. Apply zones and sensitivity from HQ. Applying a zone does not filter detections.
- Tamper and offline self-report. SD failure, OA down, time skew, auth rejection, and session restored are faults. OA down does not invent alerts.
- Config reconcile. `desired_state` from HQ is the source of truth.

Stays at HQ: multi-tenant store, severity and vision-language ranking, dispatch UI, cross-camera history and site patterns.

## Protocol

One session per camera. Production wire is MQTT 5 over mutual TLS. Lab and tests use the same JSON on an in-process session or on HTTPS so CI does not need a broker. Topic ACLs match the MQTT broker.

Client certificate CN: `camera:{tenant}:{site}:{camera}`.

| Direction | Message | Topic | Purpose |
| --- | --- | --- | --- |
| ACAP → HQ | enroll | `acap/{tenant}/{site}/{camera}/enroll` | camera id, site id, firmware, capabilities, mosaic and detail URLs |
| ACAP → HQ | heartbeat | `acap/{tenant}/{site}/{camera}/heartbeat` | temp, SD, uplink, OA, queue depth |
| ACAP → HQ | alert.created | `acap/{tenant}/{site}/{camera}/alert/created` | OA primitive, local alert id, camera time, monotonic offset. QoS 1 |
| ACAP → HQ | clip.ready | `acap/{tenant}/{site}/{camera}/clip/ready` | alert id, `ready` or `failed`, metadata. Bytes go by a separate PUT |
| ACAP → HQ | fault | `acap/{tenant}/{site}/{camera}/fault` | sd, time skew, OA, auth, session restored |
| HQ → ACAP | desired_state | `hq/{tenant}/{site}/{camera}/desired` | profiles, OA zones, upload cap, saturated, HQ endpoint |
| HQ → ACAP | alert.ack | `hq/{tenant}/{site}/{camera}/alert/ack` | operator ack or close, mirrored locally |
| HQ → ACAP | live | `hq/{tenant}/{site}/{camera}/live` | `open`/`close` for `mosaic` or `detail` |

Clip bytes: ACAP asks HQ for a short-lived upload ticket bound to `camera_id + local_alert_id`, then HTTPS PUT. The camera never holds a long-lived object-store credential. Ticket TTL is 15 minutes.

Ordering and delivery:

- Publish `alert.created` before upload starts. Local export may follow the publish; it must not precede it when the session is up.
- If HQ is unreachable, buffer the alert and the clip file on SD and drain oldest-first on reconnect. Retries reuse the local alert id. HQ upserts.
- The governor delays uploads; it does not delete them.
- A camera certificate may publish only its own `acap/{tenant}/{site}/{camera}/…` topics.

## ACAP internals

- Session. Connect, backoff, enroll, apply `desired_state`, ack, and live commands.
- OA bridge. Map an active detection to a local alert. Same class + zone within 2s updates that alert. Inactive is a clear, not an alert. Zone config does not drop detections.
- Recorder. `EnsureRecording` is sticky. Export uses a 2s/3s window, retries once, then marks the clip failed. Recording is never turned off because an upload is queued.
- Uploader. Ticket, PUT, then `clip.ready`. One upload at a time. Failure marks `clip_status=failed` and leaves the alert.
- Streams. Ensure mosaic and detail profiles. Detail open fails when saturated or a clip upload is in flight.
- Governor. Alert and mosaic always admitted. Detail shed first. Clip upload delayed when saturated or when one upload is already in flight.
- Health. Heartbeat and fault messages.
- Local queue. File-backed JSON (embedded store, no cgo). Survives restart. Ack removes an item from the pending set. Unacked items are never deleted to catch up.

Config surface: HQ `desired_state`. v1 live URLs must be `rtsp://` to a private or loopback host.

## Failure behavior

| Failure | On camera | At HQ |
| --- | --- | --- |
| Session down | Buffer alerts and clip files. Keep recording and OA. Exponential reconnect is the session owner's job; the queue survives it | Cameras go stale after 45s without a heartbeat. Open alerts stay |
| Clip export fails | Retry once. `alert.created` still sent. Then `clip.ready` with `failed` | Alert visible, `clip_status=failed` |
| Upload fails or governor holds it | Requeue and drain oldest first. Never drop. Hard PUT failure → `failed` | Alert stays. Held uploads stay `pending`; hard failures become `failed` |
| OA unavailable | One fault. No synthetic alerts | Operators see the fault |
| Time skew > 5s | One fault. Alert still carries camera time and offset | UI can flag the window |
| Auth rejected | Stop uploads and further alert publishes. Emit `enroll_rejected`. Queue kept | Audit the fault |
| Process restart | Reload the queue, enroll again | Duplicate `alert.created` is one row |
| Uplink saturated | Shed detail, delay clip uploads, keep mosaic and alerts | Tiles may show degraded; alerts still arrive |

Non-goals: the ACAP never invents severity, and it never deletes an unacked alert to catch up.

## HQ companion (this slice)

- Broker rules: per-camera identity, topic ACL scoped by tenant → site → camera. MQTT 5 is the production binding; the process in this repo enforces the same ACL on the HTTP and in-process bindings.
- Ingest upserts Postgres-shaped rows (tests use the same keys in memory) and publishes `alert.received` and `alert.clip_ready`.
- Upload ticket API. PUT URL bound to tenant, site, camera, and local alert id.
- Desired-state API. Pushed on change; available to the camera on enroll.
- Enrollment CA is represented by the CN parser and an admin ack/desired stub. Issuing real certificates needs the HQ CA and is not done in this repo.
- Operator ack is stored so `alert.ack` can be tested. There is no dispatch UI.
- Every row is keyed `tenant_id → site_id → camera_id`.

Schema: `acaplink/schema/postgres.sql`. The memory store used in tests enforces the same primary key.

## Data model

Alert row: tenant, site, camera, local alert id, class, zone, camera time, mono offset (ms), clip status (`pending`, `ready`, `failed`), object key, byte length, sha256, pre/post roll, reason. Primary key `(tenant_id, site_id, camera_id, local_alert_id)`.

A second `alert.created` updates class, zone, time, and offset and does not downgrade clip status. `clip.ready` sets status, object key, and reason.

Camera row: identity, firmware, mosaic URL, detail URL, last heartbeat, stale flag, OA active, queue depth. Stale does not delete alerts.

## Testing

Covered without Docker, Postgres, or a MQTT broker:

- OA event → one deduped local alert; a new zone or a gap past 2s → a new id; inactive → no alert.
- Queue reloads from disk; compact drops only acked items.
- Governor admits alerts and mosaic, sheds detail, and delays a second clip.
- `alert.created` is visible before export returns; the clip that follows is 2s/3s and attaches to the same id.
- Session down buffers; reconnect drains oldest-first; a second drain does not add rows.
- Export failure and upload failure leave the alert with `clip_status=failed`. Recording stays on.
- Time skew emits a fault and still stores the alert with an offset.
- OA down emits a fault and no alert. Desired zones do not filter detections.
- Auth rejection stores the fault, keeps the local queue, and does not upload.
- Duplicate `camera_id + local_alert_id` is one row.
- A site A certificate cannot publish a site B topic.
- Tickets expire and reject the wrong camera or alert id.
- Heartbeat timeout marks the camera stale and leaves alerts in place.
- HTTP relay smoke: publish, ticket PUT, read the alert back.

Hardware soak on real Axis silicon (thermal load, 20 Mbps shaping on a live uplink) needs devices and is not run here.

## Defaults

- Pre-roll 2s, post-roll 3s, dedupe 2s, one clip upload per camera.
- Time-skew fault at 5s. Heartbeat stale at 45s. Upload ticket TTL 15 minutes.
- v1 live path is VPN RTSP URLs only.

## Out of scope

Mosaic grid UI, vision-language ranking, operator console, real MQTT broker deployment, PKCS enrollment CA, and building an `.eap` with the Axis ACAP SDK.
