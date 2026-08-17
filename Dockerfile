# syntax=docker/dockerfile:1
# Multi-stage, multi-arch build for the Ejina Banner dispatch center.
# Build for both common architectures with:
#   docker buildx build --platform linux/amd64,linux/arm64 -t ejina-dispatch .

# ---- Build stage: Go 1.26 toolchain (pinned minor version, no latest) ----
FROM golang:1.26 AS builder
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/dispatch ./cmd/dispatch

# ---- Runtime stage: minimal scratch image with only the runtime files ----
FROM scratch
WORKDIR /app
COPY --from=builder /out/dispatch /app/dispatch
COPY config.json /app/config.json
USER 65532:65532
EXPOSE 48002
ENTRYPOINT ["/app/dispatch"]
