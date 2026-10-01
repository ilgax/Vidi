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
COPY services/mdm/pool.patch /tmp/pool.patch
COPY services/mdm/vidi_pool.go services/mdm/vidi_pool_test.go /build/storage/pgsql/
RUN sed -i 's/\r$//' /tmp/pool.patch \
    && git apply --check /tmp/pool.patch \
    && git apply /tmp/pool.patch

# Shared reviewed envelope codec; only this adapter decrypts for device delivery.
COPY services/core/relaysecure /build/storage/pgsql/relaysecure
COPY services/mdm/vidi_relay.go services/mdm/vidi_relay_test.go /build/storage/pgsql/
COPY services/mdm/vidi_relay_dump_test.go /build/service/dump/
COPY services/mdm/vidi_relay_identity*.go /build/http/mdm/
COPY services/mdm/relay.patch /tmp/relay.patch
COPY services/mdm/relay-storage.sql /build/storage/pgsql/vidi_relay_storage.sql
RUN git apply --check /tmp/relay.patch && git apply /tmp/relay.patch

# App remediation delivery authorizes current policy and fresh evidence in Core.
COPY services/mdm/vidi_profile_repair*.go /build/storage/pgsql/
COPY services/mdm/vidi_app_remediation*.go /build/storage/pgsql/
COPY services/mdm/app-remediation.patch /tmp/app-remediation.patch
RUN git apply --check /tmp/app-remediation.patch && git apply /tmp/app-remediation.patch

# Secure Lock fences the final HTTP handoff against current desired state.
COPY services/mdm/vidi_secure_lock*.go /build/http/mdm/
COPY services/mdm/vidi_lock_storage_test.go /build/storage/pgsql/
COPY services/mdm/secure-lock-storage.sql /build/storage/pgsql/vidi_secure_lock_storage.sql
COPY services/mdm/secure-lock.patch /tmp/secure-lock.patch
RUN git apply --check /tmp/secure-lock.patch && git apply /tmp/secure-lock.patch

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

RUN CGO_ENABLED=0 go test ./storage/pgsql -run '^TestVidi' ./storage/pgsql/relaysecure ./service/dump ./http/mdm \
    && CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=${NANOMDM_VERSION}" \
    -o /nanomdm ./cmd/nanomdm

# ── Runtime image ──────────────────────────────────────────────────────────────
FROM alpine:3.22
RUN apk add --no-cache postgresql-client
COPY --from=builder /nanomdm /nanomdm
COPY --chmod=0644 --from=builder /build/storage/pgsql/schema.sql /usr/local/share/nanomdm/schema.sql
COPY --chmod=0644 services/mdm/init-db.sh /init-db.sh
COPY --chmod=0644 services/mdm/relay-storage.sql /usr/local/share/nanomdm/relay-storage.sql
COPY --chmod=0644 services/mdm/secure-lock-storage.sql /usr/local/share/nanomdm/secure-lock-storage.sql
RUN chmod 0755 /usr/local/share/nanomdm

LABEL org.opencontainers.image.source="https://github.com/micromdm/nanomdm" \
      org.opencontainers.image.version="v0.9.0" \
      org.opencontainers.image.revision="54b9eaf13b03e5f5b64965469964717347660fa5"

USER 65534

# NanoMDM listens on :9000 by default.
EXPOSE 9000

ENTRYPOINT ["/nanomdm"]
