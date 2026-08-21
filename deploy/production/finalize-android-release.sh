#!/usr/bin/env bash
# Advertise a Play-published Android release after its application deployment
# has completed the public production smoke gate.
set -Eeuo pipefail

release="${1:?usage: finalize-android-release.sh vX.Y.Z}"
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$repo_root"

# shellcheck disable=SC1091
source "$repo_root/deploy/production/android-version-code.sh"
if ! version_code="$(android_version_code_for_release "$release")"; then
  echo "Release must be a v-prefixed MAJOR.MINOR.PATCH tag, got: $release" >&2
  exit 64
fi

if [[ ! -f .env ]]; then
  echo "Missing production .env in $repo_root" >&2
  exit 66
fi
if [[ ! -f .deploy/active-release ]]; then
  echo "Missing .deploy/active-release; refusing to advertise Android metadata" >&2
  exit 70
fi

mkdir -p .deploy
exec 9>.deploy/production-deploy.lock
if ! flock -n 9; then
  echo "Another deployment or release finalization is already running" >&2
  exit 75
fi

active_release="$(<.deploy/active-release)"
if [[ "$active_release" != "$release" ]]; then
  echo "Active release is $active_release, not $release; refusing to advertise Android metadata" >&2
  exit 70
fi

expected_image_tag="${release#v}"
if [[ ! -f .deploy/image-tag.env ]]; then
  echo "Missing .deploy/image-tag.env; refusing to advertise Android metadata" >&2
  exit 70
fi
recorded_image_tag="$(sed -n 's/^VIDI_IMAGE_TAG=//p' .deploy/image-tag.env)"
if [[ "$recorded_image_tag" != "$expected_image_tag" ]]; then
  echo "Recorded image tag is $recorded_image_tag, not $expected_image_tag; refusing to advertise Android metadata" >&2
  exit 70
fi

compose() {
  docker compose -f docker-compose.yml "$@"
}

psql_in_postgres() {
  local sql=$1
  shift
  # SQL containing psql variables must be read by psql from stdin so psql can
  # interpolate tokens such as :'release_tag' before sending SQL to PostgreSQL.
  # The broken shape was: sh "$@" "--command=$sql". Do not reintroduce it.
  # shellcheck disable=SC2016
  printf '%s\n' "$sql" | compose exec -T postgres sh -c \
    'psql --single-transaction --set=ON_ERROR_STOP=1 --tuples-only --no-align --username="$POSTGRES_USER" --dbname="$POSTGRES_DB" "$@"' \
    sh "$@"
}

# This is the only release-owned write to Android latest-version metadata.
# Both rows are written in one PostgreSQL transaction; android_minimum_version_code
# is intentionally absent and remains dashboard-owned.
psql_in_postgres \
  "INSERT INTO system_settings (key, value)
   VALUES ('android_latest_release', to_json(:'release_tag'::text)),
          ('android_latest_version_code', to_json(:'version_code'::bigint))
   ON CONFLICT (key) DO UPDATE
   SET value = EXCLUDED.value, updated_at = now();" \
  "--set=release_tag=$release" \
  "--set=version_code=$version_code"

echo "Android latest-version metadata finalized for $release (versionCode $version_code)."
