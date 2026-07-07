# Build NanoMDM from source.
# Pinned to v0.9.0 — update the tag when upgrading.
FROM golang:1.25-alpine AS builder

RUN apk add --no-cache git

WORKDIR /build
RUN git clone --depth 1 --branch v0.9.0 https://github.com/micromdm/nanomdm.git .
RUN go build -o /nanomdm ./cmd/nanomdm

# ── Runtime image ──────────────────────────────────────────────────────────────
FROM alpine:3.22
RUN apk add --no-cache netcat-openbsd postgresql-client
COPY --from=builder /nanomdm /nanomdm
COPY --from=builder /build/storage/pgsql/schema.sql /usr/local/share/nanomdm/schema.sql
COPY init-db.sh /init-db.sh

USER 65534

# NanoMDM listens on :9000 by default.
EXPOSE 9000

ENTRYPOINT ["/nanomdm"]
