#!/usr/bin/env bash
set -Eeuo pipefail

# Certbot runs the deploy hook once per renewed lineage. Route Relay renewals to
# the Relay TLS helper and every other lineage to the proxy TLS helper so the
# two certificate sets can never overwrite each other. The lineage name decides
# when present; domain context is only a fallback for manual invocations.
lineage="${RENEWED_LINEAGE:-}"
relay_domain="${RELAY_DOMAIN:-relay.vidi.ilgax.dev}"

if [[ -n "$lineage" ]]; then
  if [[ "$(basename "$lineage")" == "$relay_domain" ]]; then
    exec bash /opt/vidi/deploy/sync-relay-certificates.sh
  fi
  exec bash /opt/vidi/deploy/sync-proxy-certificates.sh
fi

if [[ " ${RENEWED_DOMAINS:-} " == *" $relay_domain "* ]]; then
  exec bash /opt/vidi/deploy/sync-relay-certificates.sh
fi

exec bash /opt/vidi/deploy/sync-proxy-certificates.sh
