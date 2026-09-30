#!/usr/bin/env bash
# Deploy a published Vidi release tag from the production runtime directory.
# GitHub Actions uploads the deployment scripts and docker-compose.yml; the server
# stores only runtime configuration such as .env, certificates, and FCM credentials.
set -Eeuo pipefail

release="${1:?usage: deploy.sh vX.Y.Z}"
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$repo_root"

# shellcheck source=../operations-lock.sh
# shellcheck disable=SC1091
source "$repo_root/deploy/operations-lock.sh"

if [[ ! "$release" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "Release must be a v-prefixed MAJOR.MINOR.PATCH tag, got: $release" >&2
  exit 64
fi

if [[ ! -f .env ]]; then
  echo "Missing production .env in $repo_root" >&2
  exit 66
fi

mkdir -p .deploy
if [[ -n ${VIDI_DEPLOYMENT_LOCK_FD:-} ]]; then
  if [[ ! "$VIDI_DEPLOYMENT_LOCK_FD" =~ ^[0-9]+$ ]] ||
     [[ ! /proc/$$/fd/$VIDI_DEPLOYMENT_LOCK_FD -ef .deploy/production-deploy.lock ]]; then
    echo "Invalid inherited deployment lock" >&2
    exit 64
  fi
  # The bundle activator owns this same open file description through cutover.
  exec 9>&"$VIDI_DEPLOYMENT_LOCK_FD"
else
  exec 9>.deploy/production-deploy.lock
fi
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

# Relay is a normal service of the base Compose project; it publishes UDP/443
# directly on the dedicated listener address and never goes through nginx.
# Releases before the merge ran it as its own Compose project from
# deploy/relay.compose.yml, which rollback may restore. Drive whichever layout
# the active files declare, and only ever remove the container, never the
# issuing CA, keyring, TLS files or database state.
relay_layout=base
detect_relay_layout() {
  if compose config --services 2>/dev/null | grep -qx relay; then
    relay_layout=base
  elif [[ -f deploy/relay.compose.yml ]] && grep -q 'container_name: relay' deploy/relay.compose.yml; then
    relay_layout=legacy
  else
    # Pre-Relay releases never managed a dataplane.
    relay_layout=none
  fi
}
relay_compose() {
  case "$relay_layout" in
    base) compose "$@" ;;
    # Compose resolves .env from the first -f file's directory, so the
    # production /opt/vidi/.env must be passed explicitly.
    legacy) docker compose --env-file .env -f deploy/relay.compose.yml "$@" ;;
    *) return 0 ;;
  esac
}
remove_unmanaged_relay() {
  docker rm -f relay >/dev/null 2>&1 || true
}
# Both layouts use the fixed container name "relay" (also used by the
# certificate helper). A container owned by the other layout's project would
# block `up`, so remove it first; its replacement starts immediately after.
adopt_relay_container() {
  local expected owner
  case "$relay_layout" in
    base) expected=vidi ;;
    legacy) expected=vidi-relay ;;
    *) return 0 ;;
  esac
  owner=$(docker container inspect --format \
    '{{ index .Config.Labels "com.docker.compose.project" }}' relay 2>/dev/null) || return 0
  if [[ "$owner" != "$expected" ]]; then
    remove_unmanaged_relay
  fi
}
# Required Relay infrastructure is configuration, not a rollout gate. The base
# Compose file keeps inert fallbacks so it always parses (development, CI and
# backup tooling); production refuses them here, visibly, before anything is
# pulled or stopped. The resolved configuration contains secrets: stream it to
# the check, never write or log it.
require_relay_configuration() {
  compose config --format json | python3 -c '
import json
import sys

relay = json.load(sys.stdin).get("services", {}).get("relay") or {}
missing = []
if not (relay.get("environment") or {}).get("DATABASE_URL"):
    missing.append("RELAY_DATABASE_URL (dedicated least-privilege Relay database connection)")
listeners = [
    port.get("host_ip") or ""
    for port in relay.get("ports") or []
    if port.get("target") == 8443 and port.get("protocol") == "udp"
]
if not listeners or any(ip in ("", "127.0.0.1", "0.0.0.0", "::") for ip in listeners):
    missing.append("RELAY_PUBLIC_IP (dedicated public UDP/443 listener address)")
mounts = {volume.get("target"): volume.get("type") for volume in relay.get("volumes") or []}
if mounts.get("/run/relay-tls") != "bind":
    missing.append("RELAY_TLS_DIRECTORY (public relay certificate directory)")
if mounts.get("/run/relay-auth") != "bind":
    missing.append("RELAY_AUTH_DIRECTORY (public Relay CA trust directory containing ca.pem)")
for name in missing:
    print("Missing Relay configuration: " + name, file=sys.stderr)
sys.exit(1 if missing else 0)
'
}

# Foreground one-shot services need their exit status, not a transient Running
# state from `up --wait`. Bound SQL/initialization and stop them on failure.
initialize_service() {
  timeout --signal=TERM --kill-after=10s 180s docker compose -f docker-compose.yml \
    up --no-deps --force-recreate --abort-on-container-exit --exit-code-from "$1" "$1"
}

compatible_core_image() {
  local contract
  contract=$(docker image inspect --format \
    '{{ index .Config.Labels "io.vidi.compliance-deployment-contract" }}' \
    "ghcr.io/ilgax/vidi-core:$1") || return 1
  [[ "$contract" == observation-v1 ]]
}

start_writers() {
  compose up -d --no-deps --force-recreate --wait --wait-timeout 180 mdm || return $?
  compose up -d --no-deps --force-recreate --wait --wait-timeout 180 core
}

health_gate() {
  # Initializers have completed with writers stopped. Do not start them again
  # through dependency traversal, or recreate PostgreSQL during an app release.
  compose up -d --no-deps --remove-orphans --wait --wait-timeout 180 admin mdm core dns proxy || return $?
  # Relay always runs the real H3/QUIC dataplane; Core's global/device runtime
  # decides which devices it authorizes. Pre-Relay rollback targets skip it.
  if [[ "$relay_layout" != none ]]; then
    adopt_relay_container
    relay_compose up -d --no-deps --force-recreate --wait --wait-timeout 180 relay
  fi
}

cutover_started=false
rollback_compatible=false
stage=preparation

persist_image_tag() {
  local image_tag=$1
  local tag_file=.deploy/image-tag.env
  local temp_file=.deploy/image-tag.env.tmp
  umask 077
  printf 'VIDI_IMAGE_TAG=%s\n' "$image_tag" >"$temp_file"
  mv -f "$temp_file" "$tag_file"
}

persist_active_release() {
  local active_release=$1
  local release_file=.deploy/active-release
  local temp_file=.deploy/active-release.tmp
  umask 077
  printf '%s\n' "$active_release" >"$temp_file"
  mv -f "$temp_file" "$release_file"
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

fresh_backup_gate() {
  local work_dir=${BACKUP_WORK_HOST_DIR:-/var/lib/vidi-backup-work}
  local started backup_release=$previous_release backup_revision=$previous_db_revision initial_backup_bundle=''
  local -a receipt_arguments=()
  if [[ -z "$previous_release" ]]; then
    # A missing release marker must not bypass protection for an existing database.
    # Initial provisioning has an empty application database and no NanoMDM DB yet.
    local empty
    # These variables are expanded inside the PostgreSQL container.
    # shellcheck disable=SC2016
    empty=$(compose exec -T postgres sh -c 'psql --set ON_ERROR_STOP=1 --quiet --tuples-only --no-align --username="$POSTGRES_USER" --dbname="$POSTGRES_DB"' <<'SQL_INITIAL_DATABASE'
BEGIN READ ONLY;
SET LOCAL statement_timeout = '10s';
SET LOCAL lock_timeout = '2s';
DO $initial_database$
DECLARE
    relation record;
    contains_data boolean;
BEGIN
    PERFORM set_config('vidi.initial_database_empty', 'false', true);
    IF EXISTS (SELECT 1 FROM pg_database WHERE NOT datistemplate
               AND datname NOT IN (current_database(), 'postgres')) OR EXISTS (
        SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE c.relkind IN ('r', 'p', 'm', 'f', 'S')
          AND n.nspname NOT IN ('pg_catalog', 'information_schema')
          AND n.nspname NOT LIKE 'pg_toast%'
          AND NOT EXISTS (
              SELECT 1 FROM pg_depend d JOIN pg_extension e ON e.oid = d.refobjid
              WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid
                AND d.refclassid = 'pg_extension'::regclass AND d.deptype = 'e'
                AND e.extname = 'timescaledb'
                AND n.nspname IN ('_timescaledb_catalog', '_timescaledb_config',
                                  '_timescaledb_internal', '_timescaledb_cache')
          )
    ) THEN
        RETURN;
    END IF;

    -- A pristine Timescale image already has extension-owned catalog tables.
    -- Check its dumpable configuration as well, including user jobs and advanced
    -- sequences. Extension membership alone must not hide retained user state.
    -- extconfig/extcondition are PostgreSQL's extension dump contract.
    FOR relation IN
        SELECT c.oid, c.relkind, n.nspname, c.relname, item.condition
        FROM pg_extension e,
             unnest(e.extconfig, e.extcondition) AS item(table_oid, condition)
        JOIN pg_class c ON c.oid = item.table_oid
        JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE e.extname = 'timescaledb'
    LOOP
        IF relation.relkind = 'S' THEN
            EXECUTE format(
                'SELECT is_called OR last_value <> (SELECT seqstart FROM pg_sequence WHERE seqrelid = %s) FROM %I.%I',
                relation.oid, relation.nspname, relation.relname
            ) INTO contains_data;
        ELSIF relation.relkind IN ('r', 'p') THEN
            IF relation.nspname = '_timescaledb_catalog' AND relation.relname = 'metadata' THEN
                -- These three entries are created by the extension itself.
                EXECUTE 'SELECT EXISTS (SELECT 1 FROM _timescaledb_catalog.metadata
                         WHERE key NOT IN (''uuid'', ''install_timestamp'', ''timescaledb_version''))'
                    INTO contains_data;
            ELSE
                EXECUTE format('SELECT EXISTS (SELECT 1 FROM %I.%I %s)',
                    relation.nspname, relation.relname, coalesce(relation.condition, ''))
                    INTO contains_data;
            END IF;
        ELSE
            RETURN;
        END IF;
        IF contains_data IS DISTINCT FROM false THEN
            RETURN;
        END IF;
    END LOOP;
    PERFORM set_config('vidi.initial_database_empty', 'true', true);
END
$initial_database$;
SELECT current_setting('vidi.initial_database_empty')::boolean;
COMMIT;
SQL_INITIAL_DATABASE
    )
    if [[ "$empty" == t ]]; then
      local initial_bundle=${VIDI_INITIAL_RECOVERY_BUNDLE:-${VIDI_BUNDLE_DIGEST:-}}
      if [[ -n "$initial_bundle" ]]; then
        python3 deploy/production/release-bundle.py initial-database --root "$repo_root" \
          --release "$release" --expected-bundle "$initial_bundle" --record
      fi
      echo "Initial empty database: no pre-existing data requires a backup"
      return
    fi
    if [[ ${VIDI_RECONCILING_INTERRUPTED:-} != 1 || -z ${VIDI_INITIAL_RECOVERY_BUNDLE:-} ]]; then
      echo "Existing database has no active release identity; restore its deployment receipt before retrying" >&2
      return 70
    fi
    # A failed first deployment can already have initialized application data.
    # Require its prior empty-database admission and back up that data before
    # retrying the recorded target. The explicit initial-provisioning snapshot
    # records and verifies bounded partial schema state instead of a final version.
    python3 deploy/production/release-bundle.py initial-database --root "$repo_root" \
      --release "$release" --expected-bundle "$VIDI_INITIAL_RECOVERY_BUNDLE"
    backup_release=$release
    backup_revision=initial-provisioning
    initial_backup_bundle=$VIDI_INITIAL_RECOVERY_BUNDLE
    receipt_arguments=(--initial-bundle "$initial_backup_bundle")
  fi
  if [[ ! -d "$work_dir" ]]; then
    echo "Backup work directory is unavailable; cutover is blocked" >&2
    return 66
  fi
  started=$(date -u +%s)
  umask 077
  # Only the parent handles failure; an inherited ERR trap inside the pipeline
  # would run recovery twice and mix diagnostics into the receipt stream.
  ( trap - ERR
    compose --profile backup run -T --rm --no-deps --name vidi-deploy-backup \
    --user 0:0 --cap-add CHOWN --cap-add DAC_READ_SEARCH --cap-add SETGID --cap-add SETUID \
    --volume "$work_dir:/work" -e "VIDI_RELEASE=$backup_release" \
    -e "BACKUP_INITIAL_DEPLOYMENT_BUNDLE=$initial_backup_bundle" \
    -e BACKUP_WORK_DIR=/work -e TMPDIR=/work -e HOME=/work \
    backup backupctl create --report-json ) \
    | python3 deploy/production/backup-receipt.py --release "$backup_release" \
      --revision "$backup_revision" --started "$started" "${receipt_arguments[@]}" \
      >.deploy/predeploy-backup.pending.json
  # pipefail prevents a valid-looking report from hiding a failed container exit.
  mv -f .deploy/predeploy-backup.pending.json .deploy/predeploy-backup.json
}

install_backup_runtime() {
  local backup_image="ghcr.io/ilgax/vidi-backup:${VIDI_IMAGE_TAG:?VIDI_IMAGE_TAG is required}"
  local runtime_helper=/usr/local/sbin/vidi-install-backup-runtime
  local helper_supports_hooks=false

  # The installed helper may predate newly packaged assets. Only use it when it
  # knows how to extract the current installer set; otherwise the bootstrap
  # below installs the updated helper together with the Certbot renewal hooks.
  if [[ -x "$runtime_helper" ]] \
    && grep -Fq 'install-certbot-hooks' "$runtime_helper" 2>/dev/null; then
    helper_supports_hooks=true
  fi

  if [[ "$helper_supports_hooks" == true && ${EUID:-$(id -u)} -eq 0 ]]; then
    "$runtime_helper"
    return
  fi
  if [[ "$helper_supports_hooks" == true ]] \
    && command -v sudo >/dev/null 2>&1 \
    && sudo -n -l "$runtime_helper" >/dev/null 2>&1; then
    sudo -n "$runtime_helper"
    return
  fi

  # Bootstrap the fixed root-owned helper once. The deploy account already has
  # rootful Docker access, so this does not expand its effective privilege. The
  # bootstrap installs a sudoers rule for only /usr/local/sbin/vidi-install-backup-runtime;
  # subsequent releases use that narrow command instead of this fallback.
  local container_id temp_dir installer packaged_helper hook_installer deploy_user
  container_id=""
  temp_dir=$(mktemp -d)
  installer="$temp_dir/install-production-backup-runtime"
  packaged_helper="$temp_dir/vidi-install-backup-runtime"
  hook_installer="$temp_dir/install-certbot-hooks"
  deploy_user=""
  if [[ ${EUID:-$(id -u)} -ne 0 ]]; then
    deploy_user=$(id -un)
  fi

  cleanup_backup_runtime_extract() {
    rm -rf "$temp_dir"
    if [[ -n "${container_id:-}" ]]; then
      docker rm -f "$container_id" >/dev/null 2>&1 || true
    fi
  }
  trap cleanup_backup_runtime_extract RETURN

  container_id=$(docker create --entrypoint /bin/true "$backup_image")
  docker cp \
    "$container_id:/usr/local/share/vidi/install-production-backup-runtime" \
    "$installer"
  docker cp \
    "$container_id:/usr/local/share/vidi/vidi-install-backup-runtime" \
    "$packaged_helper"
  # Newer images ship the Certbot hook installer; historical images predate it.
  # The installer extracted from the same image decides whether it is required.
  if ! docker cp \
    "$container_id:/usr/local/share/vidi/install-certbot-hooks" \
    "$hook_installer" >/dev/null 2>&1; then
    rm -f "$hook_installer"
  fi
  test -s "$installer"
  test -s "$packaged_helper"
  chmod 0500 "$installer"
  chmod 0555 "$packaged_helper"
  if [[ -s "$hook_installer" ]]; then
    chmod 0500 "$hook_installer"
  fi

  if [[ ${EUID:-$(id -u)} -eq 0 ]]; then
    "$installer" "$release"
  elif command -v sudo >/dev/null 2>&1 && sudo -n true >/dev/null 2>&1; then
    sudo -n /usr/bin/env "VIDI_DEPLOY_USER=$deploy_user" "$installer" "$release"
  else
    docker run --rm \
      --privileged \
      --pid=host \
      --entrypoint /usr/bin/nsenter \
      "$backup_image" \
      --target 1 \
      --mount \
      --uts \
      --ipc \
      --net \
      --pid \
      --root=/proc/1/root \
      -- \
      /usr/bin/env "VIDI_DEPLOY_USER=$deploy_user" "$installer" "$release"
  fi

  cleanup_backup_runtime_extract
  trap - RETURN
}

# Required renewal plumbing is part of a healthy production rollout. The
# installed hooks must be stable wrappers that exec the active release hook.
verify_certbot_hooks() {
  local hooks_root=${VIDI_CERTBOT_HOOKS_ROOT:-/etc/letsencrypt}
  local expected_owner=root:root phase file actual
  if [[ -n ${VIDI_CERTBOT_HOOKS_ROOT:-} ]]; then
    expected_owner="$(id -un):$(id -gn)"
  fi
  for phase in pre deploy post; do
    file="$hooks_root/renewal-hooks/$phase/vidi-proxy"
    if [[ ! -f "$file" || -L "$file" ]]; then
      echo "Missing installed Certbot $phase hook: $file" >&2
      return 1
    fi
    actual="$(stat -c '%U:%G:%a' "$file")" || return 1
    if [[ "$actual" != "$expected_owner:755" ]]; then
      echo "Certbot $phase hook has unexpected ownership/mode: $actual" >&2
      return 1
    fi
    if ! grep -Fq "certbot-renewal-$phase-hook.sh" "$file"; then
      echo "Certbot $phase hook does not route through the active release" >&2
      return 1
    fi
  done
}

cleanup_legacy_ios_dns_diagnostic() {
  local legacy_container="ios-dns-diagnostic-proxy"

  # PR #16 briefly used a manually staged :4443 sidecar. The diagnostic now
  # lives on the normal production HTTPS listeners, so clean up any leftover
  # runtime artifacts after the new release is healthy. Cleanup is deliberately
  # best-effort and must never roll back an otherwise healthy deployment.
  if docker container inspect "$legacy_container" >/dev/null 2>&1; then
    echo "Removing legacy iOS DNS diagnostic sidecar"
    docker rm -f "$legacy_container" >/dev/null 2>&1 || \
      echo "Warning: could not remove $legacy_container" >&2
  fi

  rm -f \
    deploy/ios-dns-diagnostic.compose.yml \
    deploy/ios-dns-diagnostic.nginx.conf \
    || echo "Warning: could not remove legacy iOS DNS diagnostic files" >&2
}

capture_failure_diagnostics() {
  echo "Deployment failed during $stage; collecting container diagnostics before rollback" >&2
  compose ps >&2 || true
  for service in proxy dns core admin mdm mdm-init cert-init; do
    echo "Recent logs for $service:" >&2
    compose logs --no-color --tail=150 "$service" >&2 || true
  done
  if [[ "$relay_layout" != none ]]; then
    echo "Recent logs for relay:" >&2
    relay_compose logs --no-color --tail=150 relay >&2 || true
  fi
}

rollback() {
  local failed_status=$?
  trap - ERR

  capture_failure_diagnostics

  docker rm -f vidi-deploy-preflight vidi-capacity-preflight vidi-deploy-backup >/dev/null 2>&1 || true
  rm -f .deploy/predeploy-backup.pending.json
  if [[ "$cutover_started" != true ]]; then
    compose stop --timeout 30 cert-init || true
    echo "Preparation failed; existing application writers were not stopped" >&2
    exit "$failed_status"
  fi

  # Also stop a timed-out initializer: killing the Compose client alone does
  # not guarantee that its container (or database session) has exited.
  if ! compose stop --timeout 30 admin core dns mdm mdm-init cert-init; then
    remove_unmanaged_relay
    echo "Cannot stop cutover containers; manual recovery required" >&2
    exit 70
  fi
  if [[ ${VIDI_RECONCILING_INTERRUPTED:-} == 1 ]]; then
    remove_unmanaged_relay
    echo "Recovery failed; retain the recorded target and schema for another guarded recovery attempt. Writers remain stopped." >&2
    exit 70
  fi
  if [[ "$rollback_compatible" != true ]]; then
    remove_unmanaged_relay
    echo "Previous release has no verified observation-v1 compatibility contract; manual recovery required. Writers remain stopped; retain schema, keys, queues and the UTC clock marker. Deploy a corrected release using this script." >&2
    exit 70
  fi

  rollback_failed() {
    trap - ERR
    compose stop --timeout 30 admin core dns mdm mdm-init cert-init || true
    # Never leave a newer-release Relay container orphaned outside a restored
    # deployment; only the container is removed, never Relay data or keys.
    remove_unmanaged_relay
    echo "Automatic rollback failed; manual recovery required. Writers remain stopped where possible; retain all data and keys." >&2
    exit 70
  }

  if [[ -n "$previous_release" ]]; then
    if [[ -n "$previous_db_revision" ]]; then
      local current_revision
      current_revision="$(current_db_revision || true)"
      if [[ -z "$current_revision" ]]; then
        echo "Cannot determine the current database revision; refusing an unsafe application rollback" >&2
        exit 70
      fi
      if [[ "$current_revision" != "$previous_db_revision" ]]; then
        echo "Restoring database schema revision $previous_db_revision" >&2
        if ! compose run --rm --no-deps admin alembic downgrade "$previous_db_revision"; then
          echo "Database downgrade failed; refusing to start older application images" >&2
          exit 70
        fi
      fi
    fi

    # Complete/repair the NEW initializer with writers still stopped. Never
    # reapply an older view or relax the UTC role default on rollback.
    if ! initialize_service mdm-init; then
      compose stop --timeout 30 mdm-init || true
      remove_unmanaged_relay
      echo "NanoMDM contract initialization failed during rollback; manual recovery required" >&2
      exit 70
    fi

    echo "Deployment failed; restoring $previous_release" >&2
    if [[ -n ${VIDI_BUNDLE_DIGEST:-} ]]; then
      # Keep the new initializer above, then use the saved preceding Compose and
      # runtime files for every old-image startup. The helper validates both lock
      # descriptors, the current attempt and every previous file before switching.
      python3 deploy/production/release-bundle.py rollback-files --root "$repo_root" \
        --release "$previous_release" --expected-bundle "$VIDI_BUNDLE_DIGEST" || rollback_failed
    fi
    export VIDI_IMAGE_TAG="${previous_release#v}"
    # ERR traps do not re-enter while handling ERR. Check each rollback step
    # explicitly, including functions, so a second failure also stops writers.
    compose config --quiet || rollback_failed
    detect_relay_layout
    if [[ "$relay_layout" != none ]]; then
      relay_compose pull relay || rollback_failed
    else
      # The restored release predates managed Relay. Remove only the container
      # started by the failed newer release; issuer/keyring/TLS/DB state stays.
      remove_unmanaged_relay
    fi
    compose pull admin core dns mdm proxy backup || rollback_failed
    initialize_service cert-init || rollback_failed
    compose up -d --no-deps --force-recreate --wait --wait-timeout 180 admin || rollback_failed
    start_writers || rollback_failed
    health_gate || rollback_failed
    persist_image_tag "$VIDI_IMAGE_TAG" || rollback_failed
    persist_db_revision "$previous_db_revision" || rollback_failed
    persist_active_release "$previous_release" || rollback_failed
    rm -f .deploy/recovery-required || rollback_failed
  else
    rm -f .deploy/active-release
    echo "Deployment failed before a tagged release was active; existing containers were left unchanged where possible" >&2
  fi

  exit "$failed_status"
}

# docker/metadata-action publishes semver tags without the leading v.
export VIDI_IMAGE_TAG="${release#v}"
command -v timeout >/dev/null
command -v python3 >/dev/null
compose config --quiet
detect_relay_layout
if [[ "$relay_layout" != base ]]; then
  echo "docker-compose.yml does not declare the relay service" >&2
  exit 65
fi
require_relay_configuration

trap rollback ERR

# Do not pull the database image during an application release.
compose pull admin core dns mdm proxy backup
relay_compose pull relay
if ! compatible_core_image "$VIDI_IMAGE_TAG"; then
  echo "Target Core lacks the required observation-v1 deployment contract; refusing to start it" >&2
  exit 70
fi
timeout --signal=TERM --kill-after=10s 60s docker compose -f docker-compose.yml \
  run --rm --no-deps --name vidi-deploy-preflight core ./vidi-core --compliance-preflight

if [[ -n "$previous_release" ]]; then
  # A tag/version guess cannot prove that a previous projector is safe. Probe
  # image metadata only; never execute an unmarked old binary as a preflight.
  if docker pull "ghcr.io/ilgax/vidi-core:${previous_release#v}" \
    && compatible_core_image "${previous_release#v}"; then
    rollback_compatible=true
  else
    echo "Previous Core is unmarked/unavailable; a cutover failure will require manual recovery" >&2
  fi
fi
initialize_service cert-init
# Keep a running database untouched; a first installation needs a provisioned
# local database image. Application releases never pull/update that image.
compose up -d --no-deps --no-recreate --pull never --wait --wait-timeout 180 postgres

if [[ -n "$previous_release" ]]; then
  # A full outage can leave PostgreSQL stopped. Read its live revision only
  # after the existing container is healthy, before backups or writer cutover.
  # Persisted state may predate an interrupted or manual migration.
  previous_db_revision="$(current_db_revision)"
  if [[ -z "$previous_db_revision" ]]; then
    echo "Cannot record the current database revision; refusing to deploy without a safe rollback target" >&2
    exit 70
  fi
fi

# Inspect the actual server before stopping writers. Changing Compose does not
# change max_connections on an existing PostgreSQL container. Resolved config
# contains secrets: stream it directly to the gate, never write or log it.
stage=database-capacity
compose config --format json | timeout --signal=TERM --kill-after=10s 60s \
  docker compose -f docker-compose.yml run -T --rm --no-deps \
  --name vidi-capacity-preflight admin python -m app.database_capacity

stage=predeploy-backup
fresh_backup_gate

# Every deployment, including retries, uses the same writer/session boundary.
# This marker also makes an interrupted/manual-recovery cutover visible without
# changing the last successful image-tag or database-revision receipts.
printf '%s\n' "$release" >.deploy/recovery-required
cutover_started=true
stage=writer-shutdown
compose stop --timeout 30 core mdm
stage=admin-migration
compose up -d --no-deps --force-recreate --wait --wait-timeout 180 admin
stage=mdm-init
initialize_service mdm-init
stage=mdm-health
compose up -d --no-deps --force-recreate --wait --wait-timeout 180 mdm
stage=core-health
compose up -d --no-deps --force-recreate --wait --wait-timeout 180 core
stage=stack-health
health_gate

# The standard 443 proxy now owns Apple DNS diagnostics. Remove the temporary
# sidecar/files only after the replacement stack has passed its health gate.
cleanup_legacy_ios_dns_diagnostic

deployed_db_revision="$(current_db_revision)"
persist_image_tag "$VIDI_IMAGE_TAG"
persist_db_revision "$deployed_db_revision"
# Persist the immutable release before enabling timers. Any timer that fires as
# soon as systemd activates it can now derive the correct backup manifest release.
persist_active_release "$release"
install_backup_runtime
# The installer refreshes the installed Certbot hooks; verify the required
# renewal plumbing before reporting a healthy rollout.
verify_certbot_hooks
rm -f .deploy/recovery-required
trap - ERR
echo "Vidi $release is healthy."
