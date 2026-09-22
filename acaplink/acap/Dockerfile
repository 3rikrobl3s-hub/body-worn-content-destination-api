# Builds HQ Connect as an ACAP .eap.
# Context is the repository root:
#   docker build --platform=linux/amd64 -f acaplink/acap/Dockerfile --build-arg ARCH=aarch64 -t hqconnect .
# ARTPEC-8/9 cameras use aarch64. ARTPEC-6/7 cameras use armv7hf.

ARG ARCH=aarch64
ARG VERSION=12.11.0
ARG UBUNTU_VERSION=24.04
ARG REPO=axisecp
ARG SDK=acap-native-sdk

FROM golang:1.24-bookworm AS build
ARG ARCH
WORKDIR /src
COPY go.mod go.sum ./
COPY . .
RUN set -eu; \
    case "$ARCH" in \
      aarch64) GOARCH=arm64; GOARM= ;; \
      armv7hf) GOARCH=arm; GOARM=7 ;; \
      *) echo "unsupported ARCH=$ARCH" >&2; exit 1 ;; \
    esac; \
    CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" GOARM="$GOARM" \
      go build -trimpath -ldflags="-s -w" -o /out/hqconnect ./cmd/acap-connector

FROM ${REPO}/${SDK}:${VERSION}-${ARCH}-ubuntu${UBUNTU_VERSION}
COPY acaplink/acap/app/ /opt/app/
COPY --from=build /out/hqconnect /opt/app/hqconnect.bin
WORKDIR /opt/app
RUN . /opt/axis/acapsdk/environment-setup* && acap-build ./ -a hqconnect.bin
