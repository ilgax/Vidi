# Build NanoMDM from source.
# Pinned to v0.9.0 — update the tag when upgrading.
FROM golang:1.22-alpine AS builder

RUN apk add --no-cache git

WORKDIR /build
RUN git clone --depth 1 --branch v0.9.0 https://github.com/micromdm/nanomdm.git .
RUN go build -o /nanomdm ./cmd/nanomdm

# ── Runtime image ──────────────────────────────────────────────────────────────
FROM alpine:3.21
RUN apk add --no-cache netcat-openbsd
COPY --from=builder /nanomdm /nanomdm

USER 65534

# NanoMDM listens on :9000 by default.
EXPOSE 9000

ENTRYPOINT ["/nanomdm"]
