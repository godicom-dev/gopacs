# gopacs ships as one binary plus a static OHIF build. OHIF publishes no built
# dist on its GitHub releases, so the image builds the viewer from source. The
# tag is pinned; bump it deliberately.

# ---- OHIF viewer -----------------------------------------------------------
FROM --platform=$BUILDPLATFORM node:24-bookworm AS ohif
ARG OHIF_VERSION=v3.13.18
# Proxy settings are optional; CI passes none, a local build behind a proxy does.
ARG HTTP_PROXY
ARG HTTPS_PROXY
ARG NO_PROXY
ENV PNPM_HOME=/pnpm
ENV PATH=$PNPM_HOME:$PATH
RUN corepack enable
WORKDIR /src
RUN git clone --depth 1 --branch "$OHIF_VERSION" https://github.com/OHIF/Viewers.git .
RUN pnpm install --frozen-lockfile
RUN pnpm --filter @ohif/app run build:viewer

# ---- gopacs ----------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG HTTP_PROXY
ARG HTTPS_PROXY
ARG NO_PROXY
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION#v}" \
      -o /out/gopacs ./cmd/gopacs

# ---- runtime ---------------------------------------------------------------
FROM alpine:3.22
RUN apk add --no-cache ca-certificates \
 && addgroup -S gopacs \
 && adduser -S -G gopacs gopacs \
 && mkdir -p /var/lib/gopacs /ohif-dist \
 && chown gopacs:gopacs /var/lib/gopacs
COPY --from=build /out/gopacs /usr/local/bin/gopacs
COPY --from=ohif /src/platform/app/dist/ /ohif-dist/
VOLUME ["/var/lib/gopacs"]
EXPOSE 4242 8042
USER gopacs
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8042/system || exit 1
ENTRYPOINT ["gopacs"]
CMD ["-data", "/var/lib/gopacs", "-ohif", "/ohif-dist"]
