# Watchfloor design

Watchfloor is the in-house dispatch triage service for a private security firm. Headquarters runs it. Remote sites contribute Axis cameras and nothing else: no NVR, gateway, bridge, or GPU appliance.

The deployment this design is sized for is about 400 cameras across 40 to 50 sites, growing toward 100 sites. Uplinks are a mix of cellular (plan against a 20 Mbps average, 75 Mbps peak) and point-to-point links. Continuous recording stays on each camera's SD card. That card is the system of record. The cloud holds short working copies for triage only.

## What the system is for

Dispatchers see every Object Analytics detection. A fixed agent plan attaches situational context and a short clip, then asks a vision-language model for a severity and one sentence about what was observed. Humans decide what to do. The software ranks. It does not filter, auto-close, or delay publication until the model returns.

## Hard constraints

- Inference beyond the camera runs only in the cloud or at headquarters. Object Analytics on the camera is the only edge analysis.
- Cameras originate events. Cellular paths are often outbound-only, so ingest is an HTTPS POST from the camera to headquarters. Headquarters pulls a clip only when the uplink is addressable (point-to-point or a private APN). Outbound-only sites push the short clip themselves using a camera action rule.
- Live video is not the archive. The wall shows 60 to 80 low-resolution tiles. A higher-resolution stream starts only when a dispatcher asks for that camera.
- Uplink budget is enforced per site. Planned use is 70 percent of the configured capacity. A quarter of that plan is reserved for clip retrieval. The rest is the live wall. A 20 Mbps cellular site therefore plans on 14 Mbps, of which about 10.5 Mbps is live (65 tiles at 160 kbps) and 3.5 Mbps is one clip pull. Eighty tiles fit only when they are spread across sites, or on a point-to-point link.
- If the ranker, the clip fetch, or the model output is unusable, the event stays in the queue as unranked. Raw events are never dropped because reasoning failed.

## Agent plan

The agent does not choose whether to publish. Publication is the first step, in code, before any model call.

1. Persist an alert at severity `unranked` and return it to the dispatcher queue.
2. Retrieve a bounded working clip: 5 seconds before the event through 10 seconds after. Reject any export longer than 20 seconds. The SD recording is not downloaded.
3. Assemble context: tenant, site, camera, local time, the site's expected activity window, and recent detections on that camera. Context describes the scene. It is not a suppress flag.
4. Ask the vision-language ranker for a proposed severity, a confidence from 0 to 1, and one sentence naming what was observed.
5. Apply the confidence policy. Low confidence can only raise severity.
6. Write the rank back onto the same alert.

There is no tool that deletes, hides, or downgrades an alert. Closing, acknowledging, and dispatching are human dispositions stored on the alert. Closed alerts leave the active queue and remain in the record.

## Confidence policy

Severities, from most urgent to least: `critical`, `high`, `medium`, `low`, `info`. `unranked` is not a model output. It means headquarters has not produced a usable rank.

- Confidence at or above 0.60 keeps the proposed severity.
- Confidence at or above 0.35 and below 0.60 raises the proposal one step.
- Confidence below 0.35 raises the proposal to at least `high` (one step if that is already higher).
- `critical` stays `critical`.
- Missing confidence, confidence outside 0 to 1, an unknown severity, or an empty reason is an unusable assessment. The alert stays `unranked` with status `rank_failed`. The queue shows a plain failure note, not an invented observation.

Active queue order: `critical`, `high`, `unranked`, `medium`, `low`, `info`, then newest first. Unranked sits above routine ranked traffic so a ranker outage cannot bury detections under info events. Already ranked critical and high alerts stay above that band.

An Object Analytics edge with `active: false` is a clear, not a detection, and does not become an alert. Every active detection becomes an alert, including unknown serials, which are filed on the ingesting tenant as unassigned and left unranked.

## Multi-tenancy

The firm operates one deployment. Each client is a tenant. Sites, cameras, patterns, alerts, and clips belong to a tenant. Dispatcher tokens carry an explicit tenant set, or an all-tenant flag for the floor supervisor. A token that cannot see a tenant gets a not-found on that alert, clip, and live tile. Ingest tokens are tenant-scoped; a camera posts events with its tenant ingest key.

## Dispatch surfaces

- Severity-sorted active queue. A row opens the working clip, the one-sentence observation, the policy trace (proposed severity, confidence, whether it was raised), and the site context.
- Live wall. `POST /api/v1/wall/watch` admits low-res or full-res viewers. One pull per camera is shared by every dispatcher watching it. Tiles that do not fit are paused on screen with the uplink reason. They are not silently omitted from the camera list.
- Media routes require the dispatcher session. The browser cannot bypass the scheduler by requesting a stream URL for a camera that was not admitted: a paused or unwatched camera receives a slate generated at headquarters, not a pull from the site.

## Reasoner modes

- `off` (default): the plan runs, the ranker returns failure, alerts stay unranked.
- `vlm`: OpenAI-compatible chat completions call with the clip frame and the situation. Transport errors, non-JSON answers, and unusable assessments follow the same unranked path.
- `demo`: a deterministic stand-in so the console can be exercised without a model. The console states that the sentences are not from the vision model.

## Degradation

Clip fetch failure, uplink clip budget exhaustion, ranker error, and unusable model output all end in `rank_failed` / `unranked` while the alert remains active. The health endpoint reports ranker mode plus ranked and failed counts so an outage is visible.

## Out of scope

A durable database, carrier APN provisioning, Axis digest-auth streaming at scale, and identity lifecycle beyond bearer tokens. The in-memory store is the HQ process of record for this service; the SD card remains the video system of record.
