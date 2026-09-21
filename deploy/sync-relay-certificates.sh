#!/usr/bin/env bash
# Sync the dedicated relay.vidi.ilgax.dev certificate into the Relay TLS
# directory. Lineage-aware: it never copies the panel/proxy certificate and it
# never writes into the proxy TLS volume.
set -Eeuo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"

# shellcheck source=operations-lock.sh
# shellcheck disable=SC1091
source "$repo_root/deploy/operations-lock.sh"

relay_domain="${RELAY_DOMAIN:-relay.vidi.ilgax.dev}"
install_dir="${RELAY_TLS_DIRECTORY:-/etc/vidi/relay/tls}"
lineage="${RENEWED_LINEAGE:-/etc/letsencrypt/live/$relay_domain}"

# Certbot context must name the Relay lineage/domain. Refuse anything else so a
# manual or misconfigured invocation cannot move another certificate here.
if [[ -n "${RENEWED_LINEAGE:-}" && "$(basename "$RENEWED_LINEAGE")" != "$relay_domain" ]]; then
  echo "Refusing to sync non-Relay lineage into Relay TLS: $(basename "$RENEWED_LINEAGE")" >&2
  exit 64
fi
if [[ -n "${RENEWED_DOMAINS:-}" && " $RENEWED_DOMAINS " != *" $relay_domain "* ]]; then
  echo "Renewal does not include $relay_domain; Relay TLS unchanged." >&2
  exit 0
fi
if [[ -L "$install_dir" || ! -d "$install_dir" ]]; then
  echo "Relay TLS directory is unavailable: $install_dir" >&2
  exit 66
fi

fullchain="$lineage/fullchain.pem"
privkey="$lineage/privkey.pem"
for file in "$fullchain" "$privkey"; do
  if [[ ! -s "$file" || -L "$file" ]]; then
    echo "Renewed Relay certificate material is missing: $file" >&2
    exit 66
  fi
done

# Validate the renewed pair: SAN coverage, validity and a matching keypair.
if ! openssl x509 -in "$fullchain" -noout -text | grep -Fq "DNS:$relay_domain"; then
  echo "Renewed certificate does not cover $relay_domain" >&2
  exit 65
fi
if ! openssl x509 -in "$fullchain" -noout -checkend 0 >/dev/null; then
  echo "Renewed Relay certificate is expired" >&2
  exit 65
fi
cert_public="$(openssl x509 -in "$fullchain" -noout -pubkey | openssl pkey -pubin -outform DER | sha256sum)"
key_public="$(openssl pkey -in "$privkey" -pubout -outform DER | sha256sum)"
if [[ "$cert_public" != "$key_public" ]]; then
  echo "Renewed Relay certificate and private key do not match" >&2
  exit 65
fi

# Same-directory temporary files keep the final rename atomic. Numeric
# ownership is the contract; the host needs no passwd entry for UID 65532.
umask 077
staging="$(mktemp -d "$install_dir/.relay-tls-sync.XXXXXX")"
trap 'rm -rf -- "$staging"' EXIT
install -o 65532 -g 65532 -m 0440 "$fullchain" "$staging/fullchain.pem"
install -o 65532 -g 65532 -m 0440 "$privkey" "$staging/privkey.pem"
mv -f "$staging/fullchain.pem" "$install_dir/fullchain.pem"
mv -f "$staging/privkey.pem" "$install_dir/privkey.pem"
rm -rf -- "$staging"
trap - EXIT

# The Relay listener reads the pair at startup. Recreate only Relay, then
# require the real dataplane readiness contract (livez AND readyz).
tag_file=".deploy/image-tag.env"
if [[ ! -s "$tag_file" || ! -f deploy/relay.compose.yml ]]; then
  echo "Relay TLS material synchronized; relay.compose.yml or active release tag is unavailable, so Relay was not restarted."
  exit 0
fi

relay_compose() {
  docker compose --env-file .env --env-file "$tag_file" -f deploy/relay.compose.yml "$@"
}

if ! relay_compose ps --status running --services 2>/dev/null | grep -qx 'relay'; then
  echo "Relay TLS material synchronized; Relay is not running."
  exit 0
fi

relay_compose up -d --no-deps --force-recreate relay
for _ in $(seq 1 30); do
  if docker exec relay /relay --healthcheck >/dev/null 2>&1; then
    echo "Relay TLS certificate synchronized and Relay is ready."
    exit 0
  fi
  sleep 2
done

echo "Relay TLS certificate synchronized but Relay did not become ready." >&2
exit 1
