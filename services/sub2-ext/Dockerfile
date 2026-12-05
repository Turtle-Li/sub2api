ARG GOLANG_IMAGE=golang:1.27.4-alpine
FROM ${GOLANG_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/sub2-ext ./cmd/sub2-ext

FROM alpine:3.23
RUN apk add --no-cache ca-certificates tzdata && addgroup -g 10001 -S sub2ext && adduser -u 10001 -S -D -H -G sub2ext sub2ext
COPY --from=build /out/sub2-ext /usr/local/bin/sub2-ext
USER 10001:10001
ENV GOMEMLIMIT=200MiB GIN_MODE=release
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/sub2-ext"]
