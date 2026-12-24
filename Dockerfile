# syntax=docker/dockerfile:1

# --- Build stage ---
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS builder

ARG TARGETOS=linux
ARG TARGETARCH

WORKDIR /src

# Copy only module metadata and Go source files.
COPY go.mod ./
COPY cmd/ ./cmd/
COPY internal/ ./internal/

# Build a fully static, stripped, reproducible pure-Go binary with no
# outbound network access during compilation.
RUN CGO_ENABLED=0 \
    GOPROXY=off \
    GOSUMDB=off \
    GOOS=${TARGETOS} \
    GOARCH=${TARGETARCH} \
    go build \
      -trimpath \
      -buildvcs=false \
      -tags=netgo,osusergo \
      -ldflags="-s -w -buildid=" \
      -o /out/whitbypowerplant \
      ./cmd/whitbypowerplant

# Prepare minimal log directory owned by non-root UID/GID 65532:65532 so
# / and /var/log remain owned by 0:0 inside the scratch image.
RUN mkdir -p /rootfs/var/log/whitbypowerplant \
    && chown 65532:65532 /rootfs/var/log/whitbypowerplant \
    && chmod 0700 /rootfs/var/log/whitbypowerplant

# --- Runtime stage ---
# Minimal empty base image: no shell, no package manager, no libc, no SUID/SGID
# binaries, no /etc/passwd, and no CA certificates or DNS/network config
# (zero outbound networking dependencies).
FROM scratch

# Copy writable log directory tree with 65532:65532 (0700) ownership.
COPY --from=builder /rootfs /

# Copy binary as root-owned and read+execute-only (0555) so the non-root
# runtime user cannot modify or overwrite it.
COPY --from=builder --chown=0:0 --chmod=0555 /out/whitbypowerplant /whitbypowerplant

# Numeric non-root UID/GID (satisfies Kubernetes runAsNonRoot: true).
USER 65532:65532
WORKDIR /

# Unprivileged port (>1024); requires zero Linux capabilities.
EXPOSE 5900/tcp
STOPSIGNAL SIGTERM

ENTRYPOINT ["/whitbypowerplant"]
CMD ["-addr", ":5900", "-auth", "vnc", "-accept-any-password=true", "-log", "/var/log/whitbypowerplant/honeypot.jsonl"]
