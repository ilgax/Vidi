#!/usr/bin/env bash
# Sync the dedicated relay.vidi.ilgax.dev certificate into the Relay TLS
# directory. Lineage-aware: it never copies the panel/proxy certificate and it
# never writes into the proxy TLS volume. Certbot's live-directory symlinks are
# accepted only when they resolve inside this lineage's Certbot archive.
set -Eeuo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"

# shellcheck source=operations-lock.sh
# shellcheck disable=SC1091
source "$repo_root/deploy/operations-lock.sh"
# shellcheck source=relay-tls-generation.sh
# shellcheck disable=SC1091
source "$repo_root/deploy/relay-tls-generation.sh"

relay_domain="${RELAY_DOMAIN:-relay.vidi.ilgax.dev}"
install_dir="${RELAY_TLS_DIRECTORY:-/etc/vidi/relay/tls}"
lineage="${RENEWED_LINEAGE:-}"

if [[ -z "$lineage" ]]; then
  if [[ -n "${RENEWED_DOMAINS:-}" && " ${RENEWED_DOMAINS} " != *" $relay_domain "* ]]; then
    echo "Renewal does not include $relay_domain; Relay TLS unchanged." >&2
    exit 0
  fi
  lineage="/etc/letsencrypt/live/$relay_domain"
fi

# Resolve the lineage directory and require the dedicated Relay name. A panel or
# any other lineage must never reach the Relay bind mount.
if [[ ! -d "$lineage" || -L "$lineage" ]]; then
  echo "Relay certificate lineage is unavailable: $lineage" >&2
  exit 66
fi
lineage="$(realpath -e -- "$lineage")"
if [[ "$(basename "$lineage")" != "$relay_domain" ]]; then
  echo "Refusing to sync non-Relay lineage into Relay TLS: $(basename "$lineage")" >&2
  exit 64
fi
certbot_root="$(dirname "$(dirname "$lineage")")"
live_root="$(dirname "$lineage")"
allowed_archive="$certbot_root/archive/$relay_domain"
if [[ ! -d "$install_dir" || -L "$install_dir" ]]; then
  echo "Relay TLS directory is unavailable: $install_dir" >&2
  exit 66
fi

# Certbot normally installs fullchain.pem/privkey.pem as symlinks into
# /etc/letsencrypt/archive/<lineage>/. Accept them, but only when they resolve
# to regular files inside this lineage's live directory or archive.
resolve_renewed_file() {
  local name=$1 resolved
  resolved="$(realpath -e -- "$lineage/$name" 2>/dev/null)" || {
    echo "Renewed Relay certificate material is missing: $lineage/$name" >&2
    exit 66
  }
  if [[ ! -f "$resolved" || "$resolved" != *.pem ]]; then
    echo "Renewed Relay certificate material is not a regular PEM file: $lineage/$name" >&2
    exit 65
  fi
  if [[ "$resolved" != "$allowed_archive/"* && "$resolved" != "$live_root/$relay_domain/"* ]]; then
    echo "Renewed Relay certificate escapes the Certbot lineage: $name -> $resolved" >&2
    exit 65
  fi
  printf '%s\n' "$resolved"
}

resolved_fullchain="$(resolve_renewed_file fullchain.pem)"
resolved_privkey="$(resolve_renewed_file privkey.pem)"

# Validate the renewed pair: exact hostname coverage, validity and a matching
# keypair. OpenSSL's hostname verifier rejects suffix/prefix lookalikes such as
# relay.vidi.ilgax.dev.example.com that a substring SAN search would accept.
if ! openssl verify -partial_chain -CAfile "$resolved_fullchain" \
  -verify_hostname "$relay_domain" "$resolved_fullchain" >/dev/null 2>&1; then
  echo "Renewed certificate does not cover $relay_domain" >&2
  exit 65
fi
if ! openssl x509 -in "$resolved_fullchain" -noout -checkend 0 >/dev/null; then
  echo "Renewed Relay certificate is expired" >&2
  exit 65
fi
cert_public="$(openssl x509 -in "$resolved_fullchain" -noout -pubkey | openssl pkey -pubin -outform DER | sha256sum)"
key_public="$(openssl pkey -in "$resolved_privkey" -pubout -outform DER | sha256sum)"
if [[ "$cert_public" != "$key_public" ]]; then
  echo "Renewed Relay certificate and private key do not match" >&2
  exit 65
fi

# Keep a consistent pre-existing pair addressable before switching generations.
relay_tls_baseline "$install_dir"
previous_generation="$(relay_tls_current_target "$install_dir" || true)"

generation="$(relay_tls_stage "$install_dir" "$resolved_fullchain" "$resolved_privkey")"
relay_tls_switch "$install_dir" "$generation"

# The Relay listener reads the pair through the pointer at startup. Recreate
# only Relay, then require the real dataplane readiness contract. Pruning keeps
# the rollback generation until activation has actually succeeded.
tag_file=".deploy/image-tag.env"
# Relay is a service of the base Compose project; releases before the merge ran
# it from deploy/relay.compose.yml, which a rollback may have restored.
relay_project=()
if [[ -f docker-compose.yml ]] && grep -Eq '^  relay:[[:space:]]*$' docker-compose.yml; then
  relay_project=(-f docker-compose.yml)
elif [[ -f deploy/relay.compose.yml ]]; then
  relay_project=(-f deploy/relay.compose.yml)
fi
if [[ ! -s "$tag_file" || ${#relay_project[@]} -eq 0 ]]; then
  relay_tls_prune "$install_dir"
  echo "Relay TLS generation $generation activated; the Relay Compose service or active release tag is unavailable, so Relay was not restarted."
  exit 0
fi

relay_compose() {
  docker compose --env-file .env --env-file "$tag_file" "${relay_project[@]}" "$@"
}

if ! relay_compose ps --status running --services 2>/dev/null | grep -qx 'relay'; then
  relay_tls_prune "$install_dir"
  echo "Relay TLS generation $generation activated; Relay is not running."
  exit 0
fi

relay_compose up -d --no-deps --force-recreate relay
for _ in $(seq 1 30); do
  if docker exec relay /relay --healthcheck >/dev/null 2>&1; then
    relay_tls_prune "$install_dir"
    echo "Relay TLS generation $generation activated and Relay is ready."
    exit 0
  fi
  sleep 2
done

# A failed restart must not leave the new generation active with a Relay that
# cannot load it. Restore the previous consistent generation when one exists.
if [[ -n "$previous_generation" ]]; then
  relay_tls_switch "$install_dir" "$previous_generation"
  relay_compose up -d --no-deps --force-recreate relay || true
  echo "Relay did not become ready; restored Relay TLS generation $previous_generation." >&2
else
  echo "Relay did not become ready after activating generation $generation." >&2
fi
relay_tls_prune "$install_dir"
exit 1