# PURU-AI — launcher + core + updater.
# Runtime uses the launcher; core is baked in-image (no download required).
FROM golang:1.26-alpine AS build

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/puru ./cmd/launcher \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/puru-core ./cmd/puru \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/puru-updater ./cmd/updater

# Runtime stage
FROM alpine:3.20

# tini as PID 1 reaps orphaned exec grandchildren.
RUN apk add --no-cache ca-certificates tzdata tini git curl github-cli

WORKDIR /app
COPY --from=build /out/puru /usr/local/bin/puru
COPY --from=build /out/puru-core /app/puru-core
COPY --from=build /out/puru-updater /app/puru-updater
COPY --from=build /app/example.config.json ./example.config.json

# Lightweight profile: heap cap 50MB (main.go also sets it via debug.SetMemoryLimit).
ENV GOMEMLIMIT=50MiB
ENV PURU_CORE_PATH=/app/puru-core
ENV PURU_BIN_DIR=/root/.puru/bin
# Config + workspace live here; mount a volume to persist.
VOLUME ["/root/.puru"]

ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/puru"]
CMD ["gateway", "--health", "--config", "/root/.puru/config.json"]
