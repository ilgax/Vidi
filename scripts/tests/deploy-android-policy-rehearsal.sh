#!/usr/bin/env bash
set -euo pipefail

work_dir="$(mktemp -d)"
trap 'rm -rf "$work_dir"' EXIT

repo_dir="$work_dir/repo"
fake_bin="$work_dir/bin"
command_log="$work_dir/docker.log"
db_state="$work_dir/db-revision"
policy_state="$work_dir/android-policy"
mkdir -p "$repo_dir/deploy/production" "$repo_dir/.deploy" "$fake_bin"

cp deploy/production/deploy.sh "$repo_dir/deploy/production/deploy.sh"
: >"$repo_dir/.env"
: >"$repo_dir/docker-compose.yml"
printf 'v1.2.2\n' >"$repo_dir/.deploy/active-release"
printf 'oldrev\n' >"$repo_dir/.deploy/db-revision"
printf 'oldrev\n' >"$db_state"
printf '{"android_latest_release":"v1.2.2","android_latest_version_code":1202}\n' >"$policy_state"

cat >"$fake_bin/flock" <<'EOF'
#!/usr/bin/env bash
exit 0
EOF

cat >"$fake_bin/docker" <<'EOF'
#!/usr/bin/env bash
set -Eeuo pipefail

printf '%s|docker %s\n' "${VIDI_IMAGE_TAG:-unset}" "$*" >>"$REHEARSAL_COMMAND_LOG"

if [[ "$*" == *"jsonb_each"* || "$*" == *"system_settings"* || "$*" == *"to_json("* || "$*" == *"ANDROID_LATEST"* ]]; then
  echo "deploy.sh attempted to mutate Android metadata" >&2
  exit 91
fi

case "${1:-}" in
  create)
    echo "fake-backup-runtime-container"
    exit 0
    ;;
  cp)
    source_path=${2:?source path required}
    destination=${3:?destination required}
    if [[ "$source_path" != "fake-backup-runtime-container:/usr/local/share/vidi/install-production-backup-runtime" ]]; then
      echo "unexpected backup runtime extraction path: $source_path" >&2
      exit 92
    fi
    cat >"$destination" <<'INSTALLER'
#!/usr/bin/env bash
set -euo pipefail
release=${1:?release required}
[[ "$release" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
INSTALLER
    chmod +x "$destination"
    exit 0
    ;;
  rm)
    exit 0
    ;;
  run)
    # Production's deploy user intentionally has Docker access but not
    # passwordless sudo. The fallback must therefore use the pinned backup
    # image as a one-shot nsenter bridge into the host namespaces.
    [[ "$*" == *"--privileged --pid=host --entrypoint /usr/bin/nsenter"* ]]
    [[ "$*" == *"ghcr.io/ilgax/vidi-backup:"* ]]
    [[ "$*" == *"--target 1 --mount --uts --ipc --net --pid --root=/proc/1/root --"* ]]
    exit 0
    ;;
esac

case "$*" in
  *"exec -T postgres"*)
    cat "$REHEARSAL_DB_STATE"
    ;;
  *"up -d --remove-orphans --wait --wait-timeout 180"*)
    printf 'newrev\n' >"$REHEARSAL_DB_STATE"
    ;;
esac
EOF

cat >"$fake_bin/sudo" <<'EOF'
#!/usr/bin/env bash
# Match production: deploy user does not have passwordless sudo.
exit 1
EOF

chmod +x "$fake_bin/docker" "$fake_bin/flock" "$fake_bin/sudo"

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
if ! grep -Fq 'docker run --rm --privileged --pid=host --entrypoint /usr/bin/nsenter ghcr.io/ilgax/vidi-backup:1.2.3' "$command_log"; then
  echo "deploy.sh did not use the Docker privilege bridge when passwordless sudo was unavailable" >&2
  exit 1
fi

if PATH="$fake_bin:$PATH" bash "$repo_dir/deploy/production/deploy.sh" v1.2.4-rc1 >/dev/null 2>&1; then
  echo "Invalid prerelease tag was accepted" >&2
  exit 1
fi

echo "Application deployment leaves Android latest metadata unchanged and installs backup runtime without interactive sudo."
