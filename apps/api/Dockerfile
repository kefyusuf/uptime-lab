FROM golang:1.27.5-alpine3.24@sha256:b06f2e2c1335c73a9a528db388690cf5190e2d93d1352bfe962ddd2cfc21b968 AS builder

WORKDIR /src/apps/api

COPY apps/api/go.mod apps/api/go.sum ./
RUN go mod download

COPY apps/api/ ./

RUN mkdir -p /out \
    && CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false -o /out/uptime-lab-api ./cmd/api \
    && CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false -o /out/uptime-lab-migrate ./cmd/migrate

FROM alpine:3.24.2@sha256:294b683cb724975bec92580e1e685676bd4b50bda910ddb8c51d4cabeaec77e6

LABEL org.opencontainers.image.title="uptime-lab-api" \
    org.opencontainers.image.description="Go Control Plane for uptime-lab" \
    org.opencontainers.image.licenses="MIT"

RUN apk add --no-cache ca-certificates \
    && addgroup -S -g 10001 uptime \
    && adduser -S -D -H -u 10001 -G uptime uptime

COPY --from=builder /out/uptime-lab-api /usr/local/bin/uptime-lab-api
COPY --from=builder /out/uptime-lab-migrate /usr/local/bin/uptime-lab-migrate
RUN chmod 0555 /usr/local/bin/uptime-lab-api /usr/local/bin/uptime-lab-migrate

USER 10001:10001
HEALTHCHECK --interval=10s --timeout=3s --retries=3 --start-period=5s \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/readyz || exit 1
ENTRYPOINT ["/usr/local/bin/uptime-lab-api"]
