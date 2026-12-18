FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o /dispatch-center ./cmd/dispatch-center

FROM alpine:3.23
RUN apk add --no-cache ca-certificates && addgroup -S dispatch && adduser -S -G dispatch dispatch && mkdir /state && chown dispatch:dispatch /state && chmod 0700 /state
COPY --from=build /dispatch-center /usr/local/bin/dispatch-center
ENV GOMEMLIMIT=512MiB GOMAXPROCS=2 SQLITE_PATH=/state/dispatch.db
USER dispatch
HEALTHCHECK --interval=30s --timeout=5s --retries=3 CMD ["/usr/local/bin/dispatch-center", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/dispatch-center"]
