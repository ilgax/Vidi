#!/usr/bin/env bash
# Deploy a published Vidi release tag from the production runtime directory.
# GitHub Actions uploads this script and docker-compose.yml; the server stores only
# runtime configuration such as .env, certificates, and FCM credentials.
set -Eeuo pipefail

release="${1:?usage: deploy.sh vX.Y.Z}"
case "$release" in
  v[0-9]*) ;;
  *) echo "Release must be a v-prefixed version tag, got: $release" >&2; exit 64 ;;
esac

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$repo_root"

if [[ ! -f .env ]]; then
  echo "Missing production .env in $repo_root" >&2
  exit 66
fi

mkdir -p .deploy
exec 9>.deploy/production-deploy.lock
if ! flock -n 9; then
  echo "Another deployment is already running" >&2
  exit 75
fi

previous_release="$(<.deploy/active-release 2>/dev/null || true)"
compose() {
  docker compose -f docker-compose.yml "$@"
}

rollback() {
  local failed_status=$?
  trap - ERR

  if [[ -n "$previous_release" ]]; then
    echo "Deployment failed; restoring $previous_release" >&2
    export VIDI_IMAGE_TAG="${previous_release#v}"
    compose config --quiet
    compose pull admin core dns mdm proxy backup
    compose up -d --remove-orphans --wait --wait-timeout 180
  else
    echo "Deployment failed before a tagged release was active; existing containers were left unchanged where possible" >&2
  fi

  exit "$failed_status"
}
trap rollback ERR

# docker/metadata-action publishes semver tags without the leading v.
export VIDI_IMAGE_TAG="${release#v}"
compose config --quiet

# Do not pull the database image during an application release.
compose pull admin core dns mdm proxy backup
compose up -d --remove-orphans --wait --wait-timeout 180

trap - ERR
printf '%s\n' "$release" >.deploy/active-release
echo "Vidi $release is healthy."
