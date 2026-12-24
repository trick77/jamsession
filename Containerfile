# syntax=docker/dockerfile:1
# The Pi image: UI (ui/) built into the Go binary (backend/), which serves it. Port 8080, non-root.

# Build stages run on the runner's own arch (no QEMU); Go cross-compiles, the UI is arch-free.
FROM --platform=$BUILDPLATFORM node:26-alpine AS frontend
WORKDIR /app/ui
COPY ui/package.json ui/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY ui/ ./
# outDir ../backend/web/dist -> /app/backend/web/dist
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS backend
ARG TARGETOS TARGETARCH
# ship release injects the semver tag; local builds stay "dev".
ARG VERSION=dev
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
COPY --from=frontend /app/backend/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X github.com/trick77/ship/kit/version.Version=${VERSION}" -o /out/server ./cmd/server

# Pure-Go SQLite (wasm), nothing shelled out: static distroless.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=backend /out/server /app/server
# Matches user: in compose.yaml; the host's ./data must belong to it.
USER 65532:65532
EXPOSE 8080
# Exec form: distroless has no shell.
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 CMD ["/app/server", "-healthcheck"]
ENTRYPOINT ["/app/server"]
