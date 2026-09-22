# HQ Connect ACAP

On-camera package for `cmd/acap-connector`. `hqconnect.c` reads the ACAP parameters and execs `hqconnect.bin`, which enrolls with headquarters, listens on `127.0.0.1:5780` for Object Analytics posts, exports a 5-second clip from SD, and uploads it.

`vendorId` in `app/manifest.json` is the Axis example placeholder. Replace it with the id from the ACAP Service Portal before you sign a production package.

## Build the camera binaries

From the repository root:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o hqconnect.aarch64 ./cmd/acap-connector
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags='-s -w' -o hqconnect.armv7hf ./cmd/acap-connector
```

Use `hqconnect.aarch64` on ARTPEC-8 and ARTPEC-9. Use `hqconnect.armv7hf` on ARTPEC-6 and ARTPEC-7.

## Build the .eap

The package step uses the ACAP Native SDK image:

```bash
docker build --platform=linux/amd64 -f acaplink/acap/Dockerfile --build-arg ARCH=aarch64 -t hqconnect:aarch64 .
id=$(docker create hqconnect:aarch64)
docker cp "$id":/opt/app ./acaplink/acap/build-aarch64
docker rm "$id"
```

Repeat with `--build-arg ARCH=armv7hf`. The `.eap` is in the copied directory. Install it from the camera web UI (Apps) or `eap-install.sh`. On a development camera, allow unsigned apps. Set `HqEndpoint`, `Tenant`, `Site`, and `Camera` in the app settings. Those are the ACAP parameters `root.hqconnect.*`.

Point an Object Analytics action rule at `http://127.0.0.1:5780/object-analytics` with a JSON body (`class`, `zone`, `active`, `occurredAt`). Set a local VAPIX user with `HQCONNECT_VAPIX_USER` and `HQCONNECT_VAPIX_PASS` so clip export can read the SD card. Continuous recording stays on the camera; this app only copies the short window.

Lab one-shot, from a workstation:

```bash
go run ./cmd/acap-connector -hq http://127.0.0.1:8090 -tenant harbor -site dock4 -camera yard-n
```
