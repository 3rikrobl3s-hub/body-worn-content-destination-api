# ACAP ↔ HQ ingest

On-camera connector plus the minimum on-prem companion for Object Analytics ingest. The design is `docs/superpowers/specs/2026-09-21-acap-hq-ingest-design.md`.

The ACAP process detects locally, pushes `alert.created` before it uploads a ~5s clip (2s before, 3s after), and buffers both when the VPN session is down. HQ upserts alerts on `tenant + site + camera + local alert id` and never drops a row because a clip failed. Severity ranking and the dispatch wall are out of this slice.

Production transport is MQTT 5 over mutual TLS, with topics under `acap/{tenant}/{site}/{camera}/…`. This tree enforces the same JSON and ACL on an in-process session and on HTTPS (`cmd/hq-ingest`, `cmd/acap-connector`) so tests do not need a broker, Postgres, or Docker. The Postgres shape is `schema/postgres.sql`.

The camera package is `acap/`. `acap/app/hqconnect.c` reads the ACAP parameters and execs the Go connector. Build steps are in `acap/README.md`. The `.eap` step needs Docker and the ACAP Native SDK image.

```bash
go test ./acaplink/...
go run ./cmd/hq-ingest -addr 127.0.0.1:8090
go run ./cmd/acap-connector -hq http://127.0.0.1:8090 -tenant harbor -site dock4 -camera yard-n
```

Admin reads use `Authorization: Bearer dev-admin`. Camera calls send `X-Client-CN: camera:{tenant}:{site}:{camera}`.
