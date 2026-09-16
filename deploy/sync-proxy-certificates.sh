#!/usr/bin/env bash
set -Eeuo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"

# shellcheck source=operations-lock.sh
# shellcheck disable=SC1091
source "$repo_root/deploy/operations-lock.sh"

# Compose owns the development fallback /etc/letsencrypt/live/panel.example.com.
# Do not export a fallback here: shell environment overrides --env-file values,
# which can silently replace the production LETSENCRYPT_LIVE_DIR from .env.
tag_file=".deploy/image-tag.env"
if [[ ! -s "$tag_file" ]]; then
  echo "Missing active release image tag: $repo_root/$tag_file" >&2
  exit 66
fi

compose() {
  docker compose --env-file .env --env-file "$tag_file" -f docker-compose.yml "$@"
}

# Strict form of "up --no-deps --force-recreate cert-init": cert-init is a
# foreground one-shot service, so propagate its real exit code. A failed copy
# must never be followed by a misleading success/reload message.
docker compose --env-file .env --env-file "$tag_file" -f docker-compose.yml \
  up --no-deps --force-recreate --abort-on-container-exit \
  --exit-code-from cert-init cert-init

# During standalone Certbot renewal the pre-hook intentionally stops the proxy
# to free TCP/80. In that case the renewed files are already in proxy_tls and the
# post-hook will start Nginx against them, so there is nothing to reload here.
if compose ps --status running --services | grep -qx 'proxy'; then
  compose exec -T proxy nginx -t
  compose exec -T proxy nginx -s reload
  echo "Proxy TLS certificate material synchronized and Nginx reloaded."
else
  echo "Proxy TLS certificate material synchronized; proxy is not running."
fi
