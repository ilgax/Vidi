#!/usr/bin/env bash
set -euo pipefail

work_dir="$(mktemp -d)"
trap 'rm -rf "$work_dir"' EXIT

repo_dir="$work_dir/repo"
fake_bin="$work_dir/bin"
command_log="$work_dir/docker.log"
policy_state="$work_dir/android-policy"
mkdir -p "$repo_dir/deploy/production" "$repo_dir/.deploy" "$fake_bin"

cp deploy/production/finalize-android-release.sh "$repo_dir/deploy/production/finalize-android-release.sh"
cp deploy/production/android-version-code.sh "$repo_dir/deploy/production/android-version-code.sh"
: >"$repo_dir/.env"
: >"$repo_dir/docker-compose.yml"
printf 'v1.2.5\n' >"$repo_dir/.deploy/active-release"
printf 'VIDI_IMAGE_TAG=1.2.5\n' >"$repo_dir/.deploy/image-tag.env"
printf '{"android_latest_release":"v1.2.4","android_latest_version_code":1204,"android_minimum_version_code":1200}\n' >"$policy_state"

cat >"$fake_bin/flock" <<'EOF'
#!/usr/bin/env bash
exit 0
EOF

cat >"$fake_bin/docker" <<'EOF'
#!/usr/bin/env bash
set -Eeuo pipefail

printf 'docker %s\n' "$*" >>"$REHEARSAL_COMMAND_LOG"
if [[ "$*" != *"exec -T postgres"* ]]; then
  exit 0
fi
if [[ "${REHEARSAL_DB_FAILURE:-false}" == true ]]; then
  echo "simulated PostgreSQL failure" >&2
  exit 42
fi

line="$*"
before_command="${line%%--command=*}"
[[ "$before_command" == *"--set=release_tag=v1.2.5"* ]]
[[ "$before_command" == *"--set=version_code=1205"* ]]
[[ "$line" == *"--command="* ]]
printf '{"android_latest_release":"v1.2.5","android_latest_version_code":1205,"android_minimum_version_code":1200}\n' >"$REHEARSAL_POLICY_STATE"
EOF

chmod +x "$fake_bin/docker" "$fake_bin/flock"

# shellcheck disable=SC1091
source deploy/production/android-version-code.sh
test "$(android_version_code_for_release v1.2.5)" = 1205

PATH="$fake_bin:$PATH" \
  REHEARSAL_COMMAND_LOG="$command_log" \
  REHEARSAL_POLICY_STATE="$policy_state" \
  bash "$repo_dir/deploy/production/finalize-android-release.sh" v1.2.5

test "$(<"$policy_state")" = '{"android_latest_release":"v1.2.5","android_latest_version_code":1205,"android_minimum_version_code":1200}'
if grep -Eq 'jsonb_each|android_minimum_version_code' "$command_log"; then
  echo "Finalizer issued an unsafe or minimum-version metadata mutation" >&2
  exit 1
fi

# A database failure must roll back the whole metadata update.
printf '{"android_latest_release":"v1.2.4","android_latest_version_code":1204,"android_minimum_version_code":1200}\n' >"$policy_state"
set +e
PATH="$fake_bin:$PATH" \
  REHEARSAL_DB_FAILURE=true \
  REHEARSAL_COMMAND_LOG="$command_log" \
  REHEARSAL_POLICY_STATE="$policy_state" \
  bash "$repo_dir/deploy/production/finalize-android-release.sh" v1.2.5 \
  >"$work_dir/db-failure.stdout" 2>"$work_dir/db-failure.stderr"
status=$?
set -e
test "$status" -eq 42
test "$(<"$policy_state")" = '{"android_latest_release":"v1.2.4","android_latest_version_code":1204,"android_minimum_version_code":1200}'

# A stale or mismatched active release must fail before contacting PostgreSQL.
printf 'v1.2.4\n' >"$repo_dir/.deploy/active-release"
before_calls="$(wc -l <"$command_log")"
set +e
PATH="$fake_bin:$PATH" \
  REHEARSAL_COMMAND_LOG="$command_log" \
  REHEARSAL_POLICY_STATE="$policy_state" \
  bash "$repo_dir/deploy/production/finalize-android-release.sh" v1.2.5 \
  >"$work_dir/mismatch.stdout" 2>"$work_dir/mismatch.stderr"
status=$?
set -e
test "$status" -eq 70
test "$(wc -l <"$command_log")" -eq "$before_calls"
test "$(<"$policy_state")" = '{"android_latest_release":"v1.2.4","android_latest_version_code":1204,"android_minimum_version_code":1200}'

echo "Android release finalization rehearsal completed without contacting production."
