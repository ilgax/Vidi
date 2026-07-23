FROM golang:1.25-alpine AS builder

ARG NANOMDM_VERSION=v0.9.0
ARG NANOMDM_COMMIT=54b9eaf13b03e5f5b64965469964717347660fa5

RUN apk add --no-cache git

WORKDIR /build
RUN git init . \
    && git remote add origin https://github.com/micromdm/nanomdm.git \
    && git fetch --depth 1 origin "${NANOMDM_COMMIT}" \
    && git checkout --detach FETCH_HEAD \
    && test "$(git rev-parse HEAD)" = "${NANOMDM_COMMIT}"
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=${NANOMDM_VERSION}" \
    -o /nanomdm ./cmd/nanomdm

# ── Runtime image ──────────────────────────────────────────────────────────────
FROM alpine:3.22
RUN apk add --no-cache postgresql-client
COPY --from=builder /nanomdm /nanomdm
COPY --from=builder /build/storage/pgsql/schema.sql /usr/local/share/nanomdm/schema.sql
COPY init-db.sh /init-db.sh

LABEL org.opencontainers.image.source="https://github.com/micromdm/nanomdm" \
      org.opencontainers.image.version="v0.9.0" \
      org.opencontainers.image.revision="54b9eaf13b03e5f5b64965469964717347660fa5"

USER 65534

# NanoMDM listens on :9000 by default.
EXPOSE 9000

ENTRYPOINT ["/nanomdm"]
