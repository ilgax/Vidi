#!/usr/bin/env bash
set -euo pipefail

source_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
work_dir="$(mktemp -d)"
trap 'rm -rf "$work_dir"' EXIT

repo_dir="$work_dir/repo"
fake_bin="$work_dir/bin"
command_log="$work_dir/docker.log"
db_state="$work_dir/db-revision"
policy_state="$work_dir/android-policy"
mkdir -p "$repo_dir/deploy/production" "$repo_dir/.deploy" "$fake_bin"

cp "$source_root/deploy/production/deploy.sh" "$repo_dir/deploy/production/deploy.sh"
cp "$source_root/deploy/operations-lock.sh" "$repo_dir/deploy/operations-lock.sh"
cp "$source_root/deploy/production/backup-receipt.py" "$repo_dir/deploy/production/backup-receipt.py"
export BACKUP_WORK_HOST_DIR=$work_dir
: >"$repo_dir/.env"
: >"$repo_dir/docker-compose.yml"
printf 'v1.2.2\n' >"$repo_dir/.deploy/active-release"
printf 'oldrev\n' >"$repo_dir/.deploy/db-revision"
printf 'oldrev\n' >"$db_state"
printf '{"android_latest_release":"v1.2.2","android_latest_version_code":1202}\n' >"$policy_state"
for phase in pre deploy post; do
  mkdir -p "$work_dir/certbot/renewal-hooks/$phase"
  printf '#!/usr/bin/env bash\nexec bash /opt/vidi/deploy/certbot-renewal-%s-hook.sh\n' "$phase" >"$work_dir/certbot/renewal-hooks/$phase/vidi-proxy"
  chmod 0755 "$work_dir/certbot/renewal-hooks/$phase/vidi-proxy"
done
export VIDI_CERTBOT_HOOKS_ROOT="$work_dir/certbot"

bash -n \
  "$source_root/scripts/install-production-backup-runtime" \
  "$source_root/scripts/vidi-install-backup-runtime"

cat >"$fake_bin/flock" <<'EOF_FLOCK'
#!/usr/bin/env bash
exit 0
EOF_FLOCK

cat >"$fake_bin/timeout" <<'EOF_TIMEOUT'
#!/usr/bin/env bash
set -euo pipefail
[[ "$1" == --signal=TERM && "$2" == --kill-after=10s ]]
shift 3
exec "$@"
EOF_TIMEOUT

cat >"$fake_bin/docker" <<'EOF_DOCKER'
#!/usr/bin/env bash
set -Eeuo pipefail

printf '%s|docker %s\n' "${VIDI_IMAGE_TAG:-unset}" "$*" >>"$REHEARSAL_COMMAND_LOG"

if [[ "$*" == *"jsonb_each"* || "$*" == *"system_settings"* || "$*" == *"to_json("* || "$*" == *"ANDROID_LATEST"* ]]; then
  echo "deploy.sh attempted to mutate Android metadata" >&2
  exit 91
fi

case "${1:-}" in
  image)
    echo observation-v1
    exit 0
    ;;
  create)
    echo "fake-backup-runtime-container"
    exit 0
    ;;
  cp)
    source_path=${2:?source path required}
    destination=${3:?destination required}
    case "$source_path" in
      fake-backup-runtime-container:/usr/local/share/vidi/install-production-backup-runtime)
        cat >"$destination" <<'INSTALLER'
#!/usr/bin/env bash
set -euo pipefail
release=${1:?release required}
[[ "$release" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
INSTALLER
        ;;
      fake-backup-runtime-container:/usr/local/share/vidi/vidi-install-backup-runtime)
        cat >"$destination" <<'HELPER'
#!/usr/bin/env bash
exit 0
HELPER
        ;;
      fake-backup-runtime-container:/usr/local/share/vidi/install-certbot-hooks)
        cat >"$destination" <<'HOOKS'
#!/usr/bin/env bash
exit 0
HOOKS
        ;;
      *)
        echo "unexpected backup runtime extraction path: $source_path" >&2
        exit 92
        ;;
    esac
    chmod +x "$destination"
    exit 0
    ;;
  rm)
    exit 0
    ;;
  run)
    # Production's deploy user intentionally has Docker access but not
    # passwordless sudo. The one-time bootstrap must therefore use the pinned
    # backup image as an nsenter bridge, install the fixed root helper, and
    # configure only that helper for NOPASSWD sudo.
    [[ "$*" == *"--privileged --pid=host --entrypoint /usr/bin/nsenter"* ]]
    [[ "$*" == *"ghcr.io/ilgax/vidi-backup:"* ]]
    [[ "$*" == *"--target 1 --mount --uts --ipc --net --pid --root=/proc/1/root --"* ]]
    [[ "$*" == *"/usr/bin/env VIDI_DEPLOY_USER="* ]]
    [[ "$*" == *"install-production-backup-runtime v"* ]]
    exit 0
    ;;
esac

case "$*" in
  'compose -f docker-compose.yml config --services')
    printf 'postgres\nadmin\ncore\ndns\nmdm\nproxy\nrelay\n'
    ;;
  'compose -f docker-compose.yml run -T --rm --no-deps --name vidi-capacity-preflight admin python -m app.database_capacity')
    # Drain the piped Compose config like the real gate does; exiting early
    # breaks the writer's pipe and fails the deploy under pipefail.
    cat >/dev/null
    ;;
  'compose -f docker-compose.yml config --format json')
    printf '{"services":{"relay":{"environment":{"DATABASE_URL":"postgres://fixture"},"ports":[{"host_ip":"192.0.2.10","target":8443,"protocol":"udp"}],"volumes":[{"type":"bind","target":"/run/relay-tls"},{"type":"bind","target":"/run/relay-auth"}]}}}\n'
    ;;
  *'backup backupctl create --report-json')
    current=$(cat .deploy/active-release)
    revision=$(cat "$REHEARSAL_DB_STATE")
    printf '{"format":1,"snapshot_key":"rolling/%s/vidi-test-sha256_%064d.tar.age","snapshot_created_at":"%s","completed_at":%s,"release":"%s","schema":{"alembic":"%s","nanomdm":"1"},"physical_backup_checks":"passed","ciphertext_checks":"passed","signature_checks":"passed"}\n' \
      "$(date -u +%Y/%m)" 0 "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$(date -u +%s)" "$current" "$revision"
    ;;
  *"exec -T postgres"*)
    cat "$REHEARSAL_DB_STATE"
    ;;
  *"up -d --no-deps --remove-orphans --wait --wait-timeout 180 admin mdm core dns proxy"*)
    printf 'newrev\n' >"$REHEARSAL_DB_STATE"
    ;;
esac
EOF_DOCKER

cat >"$fake_bin/sudo" <<'EOF_SUDO'
#!/usr/bin/env bash
# Match production before bootstrap: deploy user does not have passwordless sudo.
exit 1
EOF_SUDO

chmod +x "$fake_bin/docker" "$fake_bin/flock" "$fake_bin/sudo" "$fake_bin/timeout"

# The legacy readiness variable is deliberately supplied here: deploy.sh must
# ignore it because Android metadata is no longer part of application deploy.
PATH="$fake_bin:$PATH" \
  ANDROID_LATEST_POLICY_READY=true \
  REHEARSAL_COMMAND_LOG="$command_log" \
  REHEARSAL_DB_STATE="$db_state" \
  bash "$repo_dir/deploy/production/deploy.sh" v1.2.3

test "$(<"$policy_state")" = '{"android_latest_release":"v1.2.2","android_latest_version_code":1202}'
test "$(<"$repo_dir/.deploy/active-release")" = v1.2.3
test "$(<"$repo_dir/.deploy/db-revision")" = newrev

# Play-disabled deployment still deploys the server but never advertises it.
PATH="$fake_bin:$PATH" \
  ANDROID_LATEST_POLICY_READY=false \
  REHEARSAL_COMMAND_LOG="$command_log" \
  REHEARSAL_DB_STATE="$db_state" \
  bash "$repo_dir/deploy/production/deploy.sh" v1.2.4

test "$(<"$policy_state")" = '{"android_latest_release":"v1.2.2","android_latest_version_code":1202}'
test "$(<"$repo_dir/.deploy/active-release")" = v1.2.4
test "$(<"$repo_dir/.deploy/db-revision")" = newrev
if grep -Eq 'jsonb_each|system_settings|to_json\(|ANDROID_LATEST' "$command_log"; then
  echo "Application deployment retained an Android metadata mutation path" >&2
  exit 1
fi
if grep -Fq 'ANDROID_LATEST_POLICY_READY' "$repo_dir/deploy/production/deploy.sh"; then
  echo "deploy.sh still inspects the removed Android readiness variable" >&2
  exit 1
fi
if ! grep -Fq 'docker create --entrypoint /bin/true ghcr.io/ilgax/vidi-backup:1.2.3' "$command_log"; then
  echo "deploy.sh did not extract backup runtime from the release backup image" >&2
  exit 1
fi
if ! grep -Fq 'docker cp fake-backup-runtime-container:/usr/local/share/vidi/install-production-backup-runtime' "$command_log"; then
  echo "deploy.sh did not copy the packaged backup runtime installer" >&2
  exit 1
fi
if ! grep -Fq 'docker cp fake-backup-runtime-container:/usr/local/share/vidi/vidi-install-backup-runtime' "$command_log"; then
  echo "deploy.sh did not copy the packaged fixed root helper" >&2
  exit 1
fi
if [[ $(id -u) -ne 0 ]] && ! grep -Fq 'docker run --rm --privileged --pid=host --entrypoint /usr/bin/nsenter ghcr.io/ilgax/vidi-backup:1.2.3' "$command_log"; then
  echo "deploy.sh did not bootstrap the fixed helper when passwordless sudo was unavailable" >&2
  exit 1
fi
if ! grep -Fq 'runtime_helper=/usr/local/sbin/vidi-install-backup-runtime' "$repo_dir/deploy/production/deploy.sh"; then
  echo "deploy.sh does not prefer the fixed root-owned backup runtime helper" >&2
  exit 1
fi
if ! grep -Fq 'sudo -n -l' "$repo_dir/deploy/production/deploy.sh"; then
  echo "deploy.sh does not check narrow sudo authorization for the fixed helper" >&2
  exit 1
fi
if ! grep -Fq 'NOPASSWD: /usr/local/sbin/vidi-install-backup-runtime' "$source_root/scripts/install-production-backup-runtime"; then
  echo "backup runtime installer does not install the narrow NOPASSWD sudo rule" >&2
  exit 1
fi
if grep -Fq 'NOPASSWD: ALL' "$source_root/scripts/install-production-backup-runtime"; then
  echo "backup runtime installer grants unrestricted passwordless sudo" >&2
  exit 1
fi

if PATH="$fake_bin:$PATH" bash "$repo_dir/deploy/production/deploy.sh" v1.2.4-rc1 >/dev/null 2>&1; then
  echo "Invalid prerelease tag was accepted" >&2
  exit 1
fi

echo "Application deployment leaves Android latest metadata unchanged and bootstraps narrow passwordless backup-runtime sudo."
