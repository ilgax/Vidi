#!/usr/bin/env bash
set -euo pipefail

work_dir="$(mktemp -d)"
trap 'rm -rf "$work_dir"' EXIT

repo_dir="$work_dir/repo"
fake_bin="$work_dir/bin"
command_log="$work_dir/docker.log"
db_state="$work_dir/db-revision"
policy_state="$work_dir/android-policy"
policy_write_log="$work_dir/android-policy-writes"
mv_count="$work_dir/mv-count"
mkdir -p "$repo_dir/deploy/production" "$repo_dir/.deploy" "$fake_bin"

cp deploy/production/deploy.sh "$repo_dir/deploy/production/deploy.sh"
cp deploy/production/android-version-code.sh "$repo_dir/deploy/production/android-version-code.sh"
: >"$repo_dir/.env"
: >"$repo_dir/docker-compose.yml"
printf 'v1.2.2\n' >"$repo_dir/.deploy/active-release"
printf 'oldrev\n' >"$repo_dir/.deploy/db-revision"
printf 'oldrev\n' >"$db_state"
printf '{"android_latest_release":"v1.2.2","android_latest_version_code":1202}\n' >"$policy_state"
: >"$policy_write_log"
printf '0\n' >"$mv_count"

cat >"$fake_bin/flock" <<'EOF'
#!/usr/bin/env bash
exit 0
EOF

cat >"$fake_bin/mv" <<'EOF'
#!/usr/bin/env bash
set -Eeuo pipefail

count=0
if [[ -f "$REHEARSAL_MV_COUNT" ]]; then
  count="$(<"$REHEARSAL_MV_COUNT")"
fi
count=$((count + 1))
printf '%s\n' "$count" >"$REHEARSAL_MV_COUNT"

if [[ "${REHEARSAL_FAIL_AFTER_POLICY:-false}" == "true" && "$count" -eq 1 ]]; then
  echo "Simulated post-policy persisted-state failure" >&2
  exit 42
fi

exec /bin/mv "$@"
EOF

cat >"$fake_bin/docker" <<'EOF'
#!/usr/bin/env bash
set -Eeuo pipefail

printf '%s|docker %s\n' "${VIDI_IMAGE_TAG:-unset}" "$*" >>"$REHEARSAL_COMMAND_LOG"

if [[ "$*" == *"jsonb_object_agg"* ]]; then
  cat "$REHEARSAL_POLICY_STATE"
  exit 0
fi

if [[ "$*" == *"to_json("* ]]; then
  release="$(sed -n 's/.*--set=release_tag=\([^ ]*\).*/\1/p' <<<"$*")"
  code="$(sed -n 's/.*--set=version_code=\([^ ]*\).*/\1/p' <<<"$*")"
  printf '{"android_latest_release":"%s","android_latest_version_code":%s}\n' "$release" "$code" >"$REHEARSAL_POLICY_STATE"
  printf 'persist:%s/%s\n' "$release" "$code" >>"$REHEARSAL_POLICY_WRITE_LOG"
  exit 0
fi

if [[ "$*" == *"jsonb_each"* ]]; then
  snapshot="$(sed -n 's/.*--set=snapshot=\([^ ]*\).*/\1/p' <<<"$*")"
  test -n "$snapshot"
  printf '%s\n' "$snapshot" >"$REHEARSAL_POLICY_STATE"
  printf 'restore:%s\n' "$snapshot" >>"$REHEARSAL_POLICY_WRITE_LOG"
  exit 0
fi

case "$*" in
  *"exec -T postgres"*)
    cat "$REHEARSAL_DB_STATE"
    ;;
  *"run --rm --no-deps admin alembic downgrade"*)
    printf 'newrev\n' >"$REHEARSAL_DB_STATE"
    ;;
  *"up -d --remove-orphans --wait --wait-timeout 180"*)
    if [[ "${VIDI_IMAGE_TAG:-}" == "2.0.0" ]]; then
      printf 'failedrev\n' >"$REHEARSAL_DB_STATE"
      exit 42
    fi
    printf 'newrev\n' >"$REHEARSAL_DB_STATE"
    ;;
esac
EOF

chmod +x "$fake_bin/docker" "$fake_bin/flock" "$fake_bin/mv"

PATH="$fake_bin:$PATH" \
  ANDROID_LATEST_POLICY_READY=true \
  REHEARSAL_COMMAND_LOG="$command_log" \
  REHEARSAL_DB_STATE="$db_state" \
  REHEARSAL_POLICY_STATE="$policy_state" \
  REHEARSAL_POLICY_WRITE_LOG="$policy_write_log" \
  REHEARSAL_MV_COUNT="$mv_count" \
  bash "$repo_dir/deploy/production/deploy.sh" v1.2.3

test "$(<"$policy_state")" = '{"android_latest_release":"v1.2.3","android_latest_version_code":1203}'
test "$(<"$repo_dir/.deploy/active-release")" = v1.2.3
test "$(<"$repo_dir/.deploy/db-revision")" = newrev

printf '0\n' >"$mv_count"
set +e
PATH="$fake_bin:$PATH" \
  ANDROID_LATEST_POLICY_READY=true \
  REHEARSAL_FAIL_AFTER_POLICY=true \
  REHEARSAL_COMMAND_LOG="$command_log" \
  REHEARSAL_DB_STATE="$db_state" \
  REHEARSAL_POLICY_STATE="$policy_state" \
  REHEARSAL_POLICY_WRITE_LOG="$policy_write_log" \
  REHEARSAL_MV_COUNT="$mv_count" \
  bash "$repo_dir/deploy/production/deploy.sh" v1.2.4 \
  >"$work_dir/failure.stdout" 2>"$work_dir/failure.stderr"
status=$?
set -e

if [[ "$status" -ne 42 ]]; then
  echo "Expected simulated deployment failure status 42, got $status" >&2
  cat "$work_dir/failure.stderr" >&2
  exit 1
fi

test "$(<"$policy_state")" = '{"android_latest_release":"v1.2.3","android_latest_version_code":1203}'
test "$(<"$repo_dir/.deploy/active-release")" = v1.2.3
test "$(<"$repo_dir/.deploy/db-revision")" = newrev
grep -Fq 'jsonb_each' "$command_log"
grep -Fq 'Deployment failed; restoring v1.2.3' "$work_dir/failure.stderr"
grep -Fxq 'persist:v1.2.4/1204' "$policy_write_log"
grep -Fxq 'restore:{"android_latest_release":"v1.2.3","android_latest_version_code":1203}' "$policy_write_log"

# A production deployment remains possible when Play publication is disabled,
# but it must retain the last known Play-installable Android version.
PATH="$fake_bin:$PATH" \
  ANDROID_LATEST_POLICY_READY=false \
  REHEARSAL_COMMAND_LOG="$command_log" \
  REHEARSAL_DB_STATE="$db_state" \
  REHEARSAL_POLICY_STATE="$policy_state" \
  REHEARSAL_POLICY_WRITE_LOG="$policy_write_log" \
  REHEARSAL_MV_COUNT="$mv_count" \
  bash "$repo_dir/deploy/production/deploy.sh" v1.2.4

test "$(<"$policy_state")" = '{"android_latest_release":"v1.2.3","android_latest_version_code":1203}'
test "$(<"$repo_dir/.deploy/active-release")" = v1.2.4

if PATH="$fake_bin:$PATH" bash "$repo_dir/deploy/production/deploy.sh" v1.2.4-rc1 >/dev/null 2>&1; then
  echo "Invalid prerelease tag was accepted" >&2
  exit 1
fi

echo "Android deployment persistence and rollback rehearsal completed without contacting production."
