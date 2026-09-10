FROM golang:1.25-alpine AS builder

ARG NANOMDM_VERSION=v0.9.0
ARG NANOMDM_COMMIT=54b9eaf13b03e5f5b64965469964717347660fa5
ARG X_CRYPTO_VERSION=v0.55.0
ARG X_NET_VERSION=v0.57.0
ARG X_SYS_VERSION=v0.47.0
ARG X_TERM_VERSION=v0.45.0
ARG X_TEXT_VERSION=v0.41.0

RUN apk add --no-cache git

WORKDIR /build
RUN git init . \
    && git remote add origin https://github.com/micromdm/nanomdm.git \
    && git fetch --depth 1 origin "${NANOMDM_COMMIT}" \
    && git checkout --detach FETCH_HEAD \
    && test "$(git rev-parse HEAD)" = "${NANOMDM_COMMIT}"

# Fail closed if a future upstream revision no longer accepts our pool cap.
COPY pool.patch /tmp/pool.patch
COPY vidi_pool.go vidi_pool_test.go /build/storage/pgsql/
RUN sed -i 's/\r$//' /tmp/pool.patch \
    && git apply --check /tmp/pool.patch \
    && git apply /tmp/pool.patch

# NanoMDM v0.9.0 still resolves golang.org/x/crypto v0.33.0, which is
# vulnerable to CVE-2026-56854. Keep the NanoMDM source commit pinned while
# overriding the affected Go module family to the reviewed fixed versions.
RUN go get \
      "golang.org/x/crypto@${X_CRYPTO_VERSION}" \
      "golang.org/x/net@${X_NET_VERSION}" \
      "golang.org/x/sys@${X_SYS_VERSION}" \
      "golang.org/x/term@${X_TERM_VERSION}" \
      "golang.org/x/text@${X_TEXT_VERSION}" \
    && test "$(go list -m -f '{{.Version}}' golang.org/x/crypto)" = "${X_CRYPTO_VERSION}" \
    && test "$(go list -m -f '{{.Version}}' golang.org/x/net)" = "${X_NET_VERSION}" \
    && test "$(go list -m -f '{{.Version}}' golang.org/x/sys)" = "${X_SYS_VERSION}" \
    && test "$(go list -m -f '{{.Version}}' golang.org/x/term)" = "${X_TERM_VERSION}" \
    && test "$(go list -m -f '{{.Version}}' golang.org/x/text)" = "${X_TEXT_VERSION}"

RUN CGO_ENABLED=0 go test ./storage/pgsql -run '^TestVidiPool' \
    && CGO_ENABLED=0 go build -trimpath \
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
