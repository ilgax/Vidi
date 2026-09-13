#!/usr/bin/env bash
set -Eeuo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"

# shellcheck source=operations-lock.sh
# shellcheck disable=SC1091
source "$repo_root/deploy/operations-lock.sh"

# The production certificate is issued for the panel host; cert-init consumes
# the matching live directory and copies only the active pair into proxy_tls.
export LETSENCRYPT_LIVE_DIR="${LETSENCRYPT_LIVE_DIR:-/etc/letsencrypt/live/panel.example.com}"

tag_file=".deploy/image-tag.env"
if [[ ! -s "$tag_file" ]]; then
  echo "Missing active release image tag: $repo_root/$tag_file" >&2
  exit 66
fi

compose() {
  docker compose --env-file .env --env-file "$tag_file" -f docker-compose.yml "$@"
}

compose up --no-deps --force-recreate cert-init
compose exec -T proxy nginx -t
compose exec -T proxy nginx -s reload

echo "Proxy TLS certificate material synchronized and Nginx reloaded."
