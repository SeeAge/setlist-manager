# SetlistManager – web app for Synology Container Manager or any Docker host.
#   docker build -t setlist-manager .
# Builds natively on the Docker host, also with the classic builder of the Synology
# Container Manager (no BuildKit, so no $BUILDPLATFORM). Images for other platforms:
#   docker buildx build --platform linux/amd64,linux/arm64 -t setlist-manager .

# Exact version, same as in go.mod: the host pulls a new tag, but would keep using a cached 1.27.
FROM golang:1.27.5-alpine AS build
# Set by buildx for cross builds; empty with the classic builder = platform of the host.
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY . .
# Shown in the app; optional. VERSION only for a release (v1.2.0), COMMIT is the full hash.
ARG VERSION
ARG COMMIT
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-$(go env GOOS)} GOARCH=${TARGETARCH:-$(go env GOARCH)} \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" -o /setlist-manager .

# Ubuntu instead of scratch for two programs that transpose recordings (internal/transpose).
# ca-certificates: without it no HTTPS connection to a Nextcloud is trusted (internal/cloud).
FROM ubuntu:24.04
RUN apt-get update && \
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends ca-certificates rubberband-cli lame && \
    rm -rf /var/lib/apt/lists/*
COPY --from=build /setlist-manager /setlist-manager
ENV SV_ADDR=:8080 \
    SV_MUSIC_DIR=/music \
    SV_BANDS_DIR=/data/bands
EXPOSE 8080
HEALTHCHECK --interval=60s --timeout=5s CMD ["/setlist-manager", "-healthcheck"]
ENTRYPOINT ["/setlist-manager"]
