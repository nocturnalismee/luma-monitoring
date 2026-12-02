# Multi-stage build per DEPLOYMENT.md section 2.
# Go/Node/Alpine versions match go.mod (1.23) and frontend toolchain.

# --- Stage 1: frontend ---
FROM node:20-alpine AS web
WORKDIR /web
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

# --- Stage 2: backend (embeds frontend and agent files) ---
FROM golang:1.23-alpine AS api
WORKDIR /src
COPY backend/go.mod backend/go.sum ./backend/
RUN cd backend && go mod download
COPY backend/ ./backend/
COPY agent/ ./agent/
RUN mkdir -p backend/internal/agentdist/files && cp agent/* backend/internal/agentdist/files/
COPY --from=web /web/dist ./backend/internal/web/dist
RUN cd backend && CGO_ENABLED=0 go build -ldflags="-s -w" -o /luma ./cmd/luma

# --- Stage 3: final image ---
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata \
 && adduser -D -u 10001 app && mkdir -p /data && chown app:app /data
COPY --from=api /luma /luma
USER app
VOLUME /data
ENV LUMA_DB_PATH=/data/luma.db
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=20s \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/luma"]
