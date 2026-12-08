# Stage 1: build the React UI.
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Stage 2: build the Go service (stdlib only).
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/wbsync ./cmd/wbsync

# Stage 3: minimal runtime.
FROM alpine:3.20
RUN adduser -D -H app \
    && mkdir -p /app/exchange /app/logs /app/data \
    && chown app:app /app/logs /app/data
WORKDIR /app
COPY --from=build /out/wbsync /app/wbsync
COPY --from=web /src/web/dist /app/web/dist
ENV STATUS_ADDR=0.0.0.0:8080 \
    EXCHANGE_FILE=/app/exchange/stocks.csv \
    LOG_FILE=/app/logs/wbsync.log \
    HISTORY_FILE=/app/data/history.jsonl \
    WEB_DIR=/app/web/dist
USER app
EXPOSE 8080
ENTRYPOINT ["/app/wbsync"]
