# syntax=docker/dockerfile:1

FROM node:26-bookworm-slim@sha256:c54438ba7af5c051f986abcbd084d07111a0c442343f3c27941806a4dddcb57c AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
COPY CHANGELOG.md /src/CHANGELOG.md
RUN npm run build

# The same Go as CI: the `toolchain` line in go.mod (CI checks they match).
FROM golang:1.26.12-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff AS server
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -ldflags "-s -w -X main.version=${VERSION} -X main.built=$(date -u +%Y-%m-%dT%H:%M:%SZ)" -o /out/browsy ./cmd/browsy
# The host-side mount helper (deploy/host-setup.md, step 11) ships in the image so
# it can be copied out: it never runs inside the container.
RUN CGO_ENABLED=0 go build -ldflags "-s -w -X main.version=${VERSION}" -o /out/browsy-mounter ./cmd/browsy-mounter

FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
# Thumbnails (libvips, ffmpeg, poppler) and disk health (smartmontools).
RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates tzdata libvips-tools ffmpeg poppler-utils smartmontools libcap2-bin \
    # SMART normally runs on the host, through browsy-mounter. For setups
    # without it, smartctl keeps the one capability it needs for USB disks
    # (CAP_SYS_RAWIO); it only takes effect if docker-compose.yml adds that
    # capability and drops no-new-privileges (see the comments there).
    && setcap cap_sys_rawio+ep /usr/sbin/smartctl \
    && apt-get purge -y libcap2-bin && apt-get autoremove -y \
    && rm -rf /var/lib/apt/lists/* \
    # No setuid/setgid programs: nothing in the image runs as anyone else.
    && find / -xdev -perm /6000 -type f -exec chmod a-s {} +
COPY --from=server /out/browsy /usr/local/bin/browsy
COPY --from=server /out/browsy-mounter /usr/local/share/browsy/browsy-mounter
COPY LICENSE.md /usr/local/share/browsy/
COPY deploy/browsy-mounter.service deploy/browsy-mounter.conf.example deploy/install-mounter.sh /usr/local/share/browsy/
ENV BROWSY_ADDR=:8080 BROWSY_DATA=/data BROWSY_DISKS_ROOT=/mnt/disks HOME=/tmp
# The owner of the files on your disks (usually your login user, 1000).
# Override with `user:` in docker-compose.yml.
USER 1000:1000
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD ["/usr/local/bin/browsy", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/browsy"]
