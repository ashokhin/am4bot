# syntax=docker/dockerfile:1

FROM golang:1.27-bookworm AS build

WORKDIR /src

# cache module downloads
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# version stamped into the binary via ldflags
ARG VERSION=docker
ARG BRANCH=unknown
ARG REVISION=unknown
ARG BUILD_USER=docker
ARG BUILD_DATE=unknown

RUN CGO_ENABLED=0 go build \
        -ldflags " \
          -X github.com/prometheus/common/version.Version=${VERSION} \
          -X github.com/prometheus/common/version.Branch=${BRANCH} \
          -X github.com/prometheus/common/version.Revision=${REVISION} \
          -X github.com/prometheus/common/version.BuildUser=${BUILD_USER} \
          -X github.com/prometheus/common/version.BuildDate=${BUILD_DATE}" \
        -o /out/ambot ./cmd/ambot

FROM alpine:3.25.1

# xvfb + xauth: only needed when chrome_stealth is enabled (see
# internal/config.Config's ChromeStealth doc comment) - the stealth path's
# headless mode runs Chrome inside a real Xvfb display instead of passing
# Chrome's own --headless flag (see internal/bot/chrome_session_linux.go),
# and shells out to `Xvfb`/`xauth` to do it. Harmless (unused) when
# chrome_stealth is off, so always installed rather than split into a
# build arg.
#
# apk upgrade: the base image is rebuilt less often than Alpine publishes
# security fixes, so pull the fixed packages in at build time. The pinned
# patch tag above (not the floating "3.24") is just so a vulnerability
# scan of this FROM line reflects a real, current build rather than
# whatever "3.24" happened to resolve to when it was last pushed.
#
# The uid/gid are fixed because the profile volume below outlives the image:
# left to adduser, they are the first free system ids, which change whenever
# Alpine adds a system user, and the bot then can't open its own profile.
RUN apk upgrade --no-cache \
    && apk add --no-cache tini chromium xvfb xauth ca-certificates tzdata \
    && addgroup -S -g 10001 ambot \
    && adduser -S -u 10001 -G ambot -h /home/ambot ambot \
    && mkdir -p /home/ambot/.cache \
    && chown -R ambot:ambot /home/ambot

COPY --from=build /out/ambot /usr/local/bin/ambot

# Set HOME explicitly so os.UserCacheDir() resolves to /home/ambot/.cache
# (Docker does not always set HOME for system users created with adduser -S)
ENV HOME=/home/ambot

USER ambot

# Mount a volume here to persist the Chrome profile (cookies/session) across
# container restarts. Without it, authentication is lost on every restart.
VOLUME ["/home/ambot/.cache"]

EXPOSE 9150

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- http://localhost:9150/metrics >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/sbin/tini", "--"]
CMD ["ambot"]
