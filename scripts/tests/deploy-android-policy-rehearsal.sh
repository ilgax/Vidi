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

case "$*" in
  *"exec -T postgres"*)
    cat "$REHEARSAL_DB_STATE"
    ;;
  *"up -d --remove-orphans --wait --wait-timeout 180"*)
    printf 'newrev\n' >"$REHEARSAL_DB_STATE"
    ;;
esac
EOF

# Production downloads the backup runtime installer from the immutable release.
# The rehearsal must stay offline, so model only that installer contract here.
cat >"$fake_bin/curl" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
output=""
while (($#)); do
  case "$1" in
    -o)
      output=$2
      shift 2
      ;;
    *)
      shift
      ;;
  esac
done
[[ -n "$output" ]]
printf '%s\n' '#!/usr/bin/env bash' 'set -euo pipefail' ': "${1:?release required}"' >"$output"
EOF

cat >"$fake_bin/sudo" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
[[ ${1:-} == -n ]] && shift
exec "$@"
EOF

chmod +x "$fake_bin/docker" "$fake_bin/flock" "$fake_bin/curl" "$fake_bin/sudo"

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

if PATH="$fake_bin:$PATH" bash "$repo_dir/deploy/production/deploy.sh" v1.2.4-rc1 >/dev/null 2>&1; then
  echo "Invalid prerelease tag was accepted" >&2
  exit 1
fi

echo "Application deployment leaves Android latest metadata unchanged."
