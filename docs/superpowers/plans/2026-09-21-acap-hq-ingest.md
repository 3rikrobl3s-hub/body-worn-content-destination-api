# ACAP ↔ HQ ingest implementation plan

Spec: `docs/superpowers/specs/2026-09-21-acap-hq-ingest-design.md`.

The camera modules, the HQ store, and the wire format share one contract, so the tasks below land in one branch rather than parallel worktrees. Tests use the memory store and an in-process or HTTP session. No Docker, Postgres, or MQTT broker.

Defaults: 2s pre-roll, 3s post-roll, 2s dedupe, one concurrent clip upload per camera, VPN RTSP URLs only.

## Tasks

1. Shared JSON contracts. Topics, CN parser, clip window, dedupe window, clip statuses, message structs. Package `acaplink/protocol`.
2. Postgres-shaped idempotent alerts. SQL in `acaplink/schema/postgres.sql`. Memory store with the same primary key, heartbeat stale that does not delete alerts, internal `alert.received` / `alert.clip_ready`.
3. Ingest session. Accept enroll, heartbeat, `alert.created`, `clip.ready`, and fault. ACL: a camera publishes only under its own prefix.
4. Upload tickets and `clip.ready`. Short-lived PUT bound to tenant, site, camera, and local alert id. Wrong camera, wrong alert, and expiry are rejected.
5. Enroll, heartbeat, and `desired_state`. Profiles, zones, upload cap, saturated flag. Operator ack stub.
6. ACAP durable queue. File-backed, survives restart, oldest-first pending, ack drops only acked items.
7. OA dedupe and governor. 2s class+zone update. Alert and mosaic always allowed. Detail shed and clip delayed under cap or saturation. Zones do not filter.
8. Session behavior. Publish `alert.created` before export/upload. Buffer while down. Drain without duplicate HQ rows. Auth rejection stops uploads.
9. Recorder, streams, health. 2s/3s export, recording stays on, VPN URL check, heartbeat and faults (OA, skew, session restored).
10. Lab smoke. `cmd/hq-ingest`, `cmd/acap-connector`, HTTP relay, acceptance tests in `acaplink/accept`.

## Not in this plan

Dispatch UI, VLM ranking, Axis `.eap` packaging, production CA, hardware soak.
