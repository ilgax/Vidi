#!/usr/bin/env bash
set -euo pipefail

work_dir="$(mktemp -d)"
trap 'rm -rf "$work_dir"' EXIT

repo_dir="$work_dir/repo"
fake_bin="$work_dir/bin"
command_log="$work_dir/docker.log"
db_state="$work_dir/db-revision"
android_policy_state="$work_dir/android-policy"
mkdir -p "$repo_dir/deploy/production" "$repo_dir/.deploy" "$fake_bin"

cp deploy/production/deploy.sh "$repo_dir/deploy/production/deploy.sh"
: >"$repo_dir/.env"
: >"$repo_dir/docker-compose.yml"
printf 'v1.2.3\n' >"$repo_dir/.deploy/active-release"
printf 'oldrev\n' >"$repo_dir/.deploy/db-revision"
printf 'oldrev\n' >"$db_state"
printf '{"android_latest_release":"v1.2.3","android_latest_version_code":1203}\n' >"$android_policy_state"

cat >"$fake_bin/flock" <<'EOF'
#!/usr/bin/env bash
exit 0
EOF

cat >"$fake_bin/docker" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail

printf '%s|docker %s\n' "${VIDI_IMAGE_TAG:-unset}" "$*" >>"$REHEARSAL_COMMAND_LOG"

if [[ "$*" == *"jsonb_each"* || "$*" == *"system_settings"* || "$*" == *"ANDROID_LATEST"* ]]; then
  echo "deploy.sh attempted to mutate Android metadata" >&2
  exit 91
fi

case "$*" in
  *"exec -T postgres"*)
    cat "$REHEARSAL_DB_STATE"
    ;;
  *"run --rm --no-deps admin alembic downgrade oldrev"*)
    printf 'oldrev\n' >"$REHEARSAL_DB_STATE"
    ;;
  *"up -d --remove-orphans --wait --wait-timeout 180"*)
    if [[ "${VIDI_IMAGE_TAG:-}" == "2.0.0" ]]; then
      printf 'newrev\n' >"$REHEARSAL_DB_STATE"
      exit 42
    fi
    ;;
esac
EOF

chmod +x "$fake_bin/docker" "$fake_bin/flock"

set +e
PATH="$fake_bin:$PATH" \
  ANDROID_LATEST_POLICY_READY=true \
  REHEARSAL_COMMAND_LOG="$command_log" \
  REHEARSAL_DB_STATE="$db_state" \
  bash "$repo_dir/deploy/production/deploy.sh" v2.0.0 \
  >"$work_dir/stdout.log" 2>"$work_dir/stderr.log"
status=$?
set -e

if [[ "$status" -ne 42 ]]; then
  echo "Expected the simulated deployment failure status 42, got $status" >&2
  cat "$work_dir/stderr.log" >&2
  exit 1
fi

require_command() {
  local expected=$1
  if ! grep -Fq "$expected" "$command_log"; then
    echo "Missing simulated deployment command: $expected" >&2
    cat "$command_log" >&2
    cat "$work_dir/stderr.log" >&2
    exit 1
  fi
}

require_command '2.0.0|docker compose -f docker-compose.yml up -d --remove-orphans --wait --wait-timeout 180'
require_command '2.0.0|docker compose -f docker-compose.yml run --rm --no-deps admin alembic downgrade oldrev'
require_command '1.2.3|docker compose -f docker-compose.yml pull admin core dns mdm proxy backup'
require_command '1.2.3|docker compose -f docker-compose.yml up -d --remove-orphans --wait --wait-timeout 180'
require_command '2.0.0|docker compose -f docker-compose.yml ps'
for service in proxy dns core admin mdm; do
  require_command "2.0.0|docker compose -f docker-compose.yml logs --no-color --tail=150 $service"
done
grep -Fq 'Deployment failed; restoring v1.2.3' "$work_dir/stderr.log"

test "$(<"$db_state")" = oldrev
test "$(<"$repo_dir/.deploy/db-revision")" = oldrev
test "$(<"$repo_dir/.deploy/active-release")" = v1.2.3
grep -Fxq 'VIDI_IMAGE_TAG=1.2.3' "$repo_dir/.deploy/image-tag.env"
test "$(<"$android_policy_state")" = '{"android_latest_release":"v1.2.3","android_latest_version_code":1203}'
if grep -Eq 'jsonb_each|system_settings|ANDROID_LATEST' "$command_log"; then
  echo "Application rollback contacted the removed Android metadata path" >&2
  exit 1
fi

echo "Deployment rollback rehearsal completed without contacting production."
