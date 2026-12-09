# syntax=docker/dockerfile:1.7
# Standalone stateless FFmpeg renderer for Creative Canvas V4 M3 exports.
# Designed to run isolated from Core API Gateway (e.g. Silicon Valley 2C4G or dedicated 4C8G).

ARG GOLANG_IMAGE=golang:1.27.4-alpine
ARG ALPINE_IMAGE=alpine:3.21

FROM ${GOLANG_IMAGE} AS builder
WORKDIR /src/backend
COPY backend/cmd/media-render ./cmd/media-render
COPY backend/internal/canvasrender ./internal/canvasrender
RUN printf 'module github.com/Wei-Shaw/sub2api\n\ngo 1.24\n' > go.mod \
  && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/sub2-media-render ./cmd/media-render

FROM ${ALPINE_IMAGE}
RUN apk add --no-cache \
    ffmpeg \
    font-noto-cjk \
    fontconfig \
    ca-certificates \
    tzdata \
  && fc-cache -f \
  && addgroup -g 10001 -S render \
  && adduser -u 10001 -S render -G render

COPY --from=builder /out/sub2-media-render /app/sub2-media-render

USER 10001:10001
EXPOSE 18092
ENV XDG_CACHE_HOME=/tmp \
    MEDIA_RENDER_ADDR=0.0.0.0:18092 \
    MEDIA_RENDER_CONCURRENCY=1 \
    MEDIA_RENDER_THREADS=2 \
    MEDIA_RENDER_TIMEOUT_SEC=180 \
    MEDIA_RENDER_FONT_PATH=/usr/share/fonts/noto/NotoSansCJK-Bold.ttc

HEALTHCHECK --interval=20s --timeout=5s --start-period=5s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:18092/healthz || exit 1

ENTRYPOINT ["/app/sub2-media-render"]
