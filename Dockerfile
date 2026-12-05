# Dockerfile（M0 初稿）

FROM golang:1.22-alpine AS builder
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/all2api ./cmd/all2api

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -u 10001 all2api \
    && mkdir -p /app/data \
    && chown -R all2api:all2api /app
WORKDIR /app
COPY --from=builder /out/all2api /app/all2api
COPY configs/config.example.json /app/configs/config.example.json
USER all2api
ENV ALL2API_CONFIG=/app/configs/config.example.json
ENV ALL2API_LISTEN=0.0.0.0:18630
ENV ALL2API_DATA_FILE=/app/data/state.json
EXPOSE 18630
HEALTHCHECK --interval=30s --timeout=2s --start-period=5s --retries=3 \
  CMD wget -q -O - http://127.0.0.1:18630/healthz || exit 1
ENTRYPOINT ["/app/all2api"]
