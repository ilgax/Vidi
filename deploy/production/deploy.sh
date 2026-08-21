#!/usr/bin/env bash
# Deploy a published Vidi release tag from the production runtime directory.
# GitHub Actions uploads the deployment scripts and docker-compose.yml; the server
# stores only runtime configuration such as .env, certificates, and FCM credentials.
set -Eeuo pipefail

release="${1:?usage: deploy.sh vX.Y.Z}"
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$repo_root"

# Keep deployment and Android release CI on the exact same version-code rule.
# Prerelease tags are rejected because the Android release workflow does not
# produce a canonical versionCode for them.
# shellcheck disable=SC1091
source "$repo_root/deploy/production/android-version-code.sh"
if ! android_latest_version_code="$(android_version_code_for_release "$release")"; then
  echo "Release must be a v-prefixed MAJOR.MINOR.PATCH tag, got: $release" >&2
  exit 64
fi

# The release workflow sets this only after the matching Android artifact has
# been published to the configured Play track. Keep direct/manual invocations
# fail-safe: they may deploy the application, but must not advertise an
# Android version that has not been confirmed installable.
android_latest_policy_ready="${ANDROID_LATEST_POLICY_READY:-false}"
case "$android_latest_policy_ready" in
  true|false) ;;
  *)
    echo "ANDROID_LATEST_POLICY_READY must be true or false" >&2
    exit 64
    ;;
esac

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

previous_release=""
previous_db_revision=""
if [[ -f .deploy/active-release ]]; then
  previous_release="$(<.deploy/active-release)"
fi
if [[ -f .deploy/db-revision ]]; then
  previous_db_revision="$(<.deploy/db-revision)"
fi
compose() {
  docker compose -f docker-compose.yml "$@"
}

persist_image_tag() {
  local image_tag=$1
  local tag_file=.deploy/image-tag.env
  local temp_file=.deploy/image-tag.env.tmp
  umask 077
  printf 'VIDI_IMAGE_TAG=%s\n' "$image_tag" >"$temp_file"
  mv -f "$temp_file" "$tag_file"
}

current_db_revision() {
  # shellcheck disable=SC2016
  compose exec -T postgres sh -c \
    'psql --tuples-only --no-align --username="$POSTGRES_USER" --dbname="$POSTGRES_DB" --command="SELECT version_num FROM alembic_version"' \
    | tr -d '[:space:]'
}

persist_db_revision() {
  local revision=$1
  local revision_file=.deploy/db-revision
  local temp_file=.deploy/db-revision.tmp
  [[ -n "$revision" ]] || return 0
  umask 077
  printf '%s\n' "$revision" >"$temp_file"
  mv -f "$temp_file" "$revision_file"
}

psql_in_postgres() {
  local sql=$1
  shift
  # shellcheck disable=SC2016
  compose exec -T postgres sh -c \
    'psql --single-transaction --set=ON_ERROR_STOP=1 --tuples-only --no-align --username="$POSTGRES_USER" --dbname="$POSTGRES_DB" "$@"' \
    sh "--command=$sql" "$@"
}

capture_android_latest_settings() {
  psql_in_postgres \
    "SELECT COALESCE(jsonb_object_agg(key, value::jsonb) FILTER (WHERE key IN ('android_latest_release', 'android_latest_version_code')), '{}'::jsonb) FROM system_settings;" \
    | tr -d '\r\n'
}

persist_android_latest_settings() {
  local release_tag=$1
  local version_code=$2
  psql_in_postgres \
    "INSERT INTO system_settings (key, value)
     VALUES ('android_latest_release', to_json(:'release_tag'::text)),
            ('android_latest_version_code', to_json(:'version_code'::bigint))
     ON CONFLICT (key) DO UPDATE
     SET value = EXCLUDED.value, updated_at = now();" \
    "--set=release_tag=$release_tag" \
    "--set=version_code=$version_code"
}

restore_android_latest_settings() {
  local snapshot=$1
  psql_in_postgres \
    "DELETE FROM system_settings WHERE key IN ('android_latest_release', 'android_latest_version_code');
     INSERT INTO system_settings (key, value)
     SELECT key, value::json
     FROM jsonb_each(:'snapshot'::jsonb)
     WHERE key IN ('android_latest_release', 'android_latest_version_code')
     ON CONFLICT (key) DO UPDATE
     SET value = EXCLUDED.value, updated_at = now();" \
    "--set=snapshot=$snapshot"
}

previous_android_latest_settings=""
android_latest_snapshot_captured=false
rollback() {
  local failed_status=$?
  trap - ERR

  if [[ "$android_latest_snapshot_captured" == true ]]; then
    if ! restore_android_latest_settings "$previous_android_latest_settings"; then
      echo "Failed to restore Android latest-version metadata; refusing to finish rollback" >&2
      exit 70
    fi
  fi

  if [[ -n "$previous_release" ]]; then
    if [[ -n "$previous_db_revision" ]]; then
      local current_revision
      current_revision="$(current_db_revision || true)"
      if [[ -z "$current_revision" ]]; then
        echo "Cannot determine the current database revision; refusing an unsafe application rollback" >&2
        exit 70
      fi
      if [[ "$current_revision" != "$previous_db_revision" ]]; then
        compose stop admin core dns mdm || true
        echo "Restoring database schema revision $previous_db_revision" >&2
        if ! compose run --rm --no-deps admin alembic downgrade "$previous_db_revision"; then
          echo "Database downgrade failed; refusing to start older application images" >&2
          exit 70
        fi
      fi
    fi

    echo "Deployment failed; restoring $previous_release" >&2
    export VIDI_IMAGE_TAG="${previous_release#v}"
    compose config --quiet
    compose pull admin core dns mdm proxy backup
    compose up --no-deps --force-recreate cert-init
    compose up -d --remove-orphans --wait --wait-timeout 180
    persist_image_tag "$VIDI_IMAGE_TAG"
    persist_db_revision "$previous_db_revision"
  else
    echo "Deployment failed before a tagged release was active; existing containers were left unchanged where possible" >&2
  fi

  exit "$failed_status"
}

# docker/metadata-action publishes semver tags without the leading v.
export VIDI_IMAGE_TAG="${release#v}"
compose config --quiet

if [[ -n "$previous_release" ]]; then
  # Record the live revision rather than trusting persisted state that may
  # have been changed by an interrupted or manual migration.
  previous_db_revision="$(current_db_revision)"
  if [[ -z "$previous_db_revision" ]]; then
    echo "Cannot record the current database revision; refusing to deploy without a safe rollback target" >&2
    exit 70
  fi
fi

if ! previous_android_latest_settings="$(capture_android_latest_settings)"; then
  echo "Cannot record the current Android latest-version metadata; refusing to deploy without a safe rollback target" >&2
  exit 70
fi
if [[ -z "$previous_android_latest_settings" ]]; then
  previous_android_latest_settings='{}'
fi
android_latest_snapshot_captured=true

trap rollback ERR

# Do not pull the database image during an application release.
compose pull admin core dns mdm proxy backup
compose up --no-deps --force-recreate cert-init
compose up -d --remove-orphans --wait --wait-timeout 180

deployed_db_revision="$(current_db_revision)"
# This remains after the Compose health gate. The workflow passes true only
# after Play publication succeeds; false keeps the last known Play-installable
# version while allowing non-Android production services to deploy.
if [[ "$android_latest_policy_ready" == true ]]; then
  persist_android_latest_settings "$release" "$android_latest_version_code"
fi
persist_image_tag "$VIDI_IMAGE_TAG"
persist_db_revision "$deployed_db_revision"
printf '%s\n' "$release" >.deploy/active-release
trap - ERR
echo "Vidi $release is healthy."
