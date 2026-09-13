#!/usr/bin/env bash
set -Eeuo pipefail
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/bin"
export BACKUP_VERIFY_STATE_DIR="$work/state" VIDI_DEPLOYMENT_ENV_FILE="$work/image-tag.env"
export REPORT_FILE="$work/report.json" SCENARIO=success
printf 'VIDI_IMAGE_TAG=1.4.2\n' > "$VIDI_DEPLOYMENT_ENV_FILE"
cat > "$REPORT_FILE" <<'JSON'
{"snapshot_key":"rolling/2026/09/vidi-test-sha256_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.tar.age","snapshot_created_at":"2026-09-11T00:00:00Z","release":"v1.4.2","schema":{"alembic":"f5b6c7d8e9a0","nanomdm":"1"},"database_checks":"passed"}
JSON
cat > "$work/bin/docker" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
case "$*" in
  *" pull "*) [[ $SCENARIO != pull_failure ]] ;;
  *" down "*) [[ $SCENARIO != cleanup_failure ]] ;;
  *"backup-verifier verify-restored"*)
    if [[ $SCENARIO == invalid_report ]]; then printf 'secret output is not a report\n'; else cat "$REPORT_FILE"; fi ;;
  *) true ;;
esac
SH
chmod 755 "$work/bin/docker"
export PATH="$work/bin:$PATH"
bash "$ROOT/deploy/verify-backup.sh"
jq -e '.status == "succeeded" and .report.database_checks == "passed" and .completed_at >= .started_at' "$BACKUP_VERIFY_STATE_DIR/latest.json" >/dev/null
cp "$BACKUP_VERIFY_STATE_DIR/last-success.json" "$work/expected-success.json"
for SCENARIO in pull_failure invalid_report cleanup_failure; do
  export SCENARIO
  if bash "$ROOT/deploy/verify-backup.sh" >/dev/null 2>&1; then
    printf 'FAIL: verifier accepted %s\n' "$SCENARIO" >&2
    exit 1
  fi
  jq -e '.status == "failed" and .exit_code != 0' "$BACKUP_VERIFY_STATE_DIR/latest.json" >/dev/null
  cmp "$work/expected-success.json" "$BACKUP_VERIFY_STATE_DIR/last-success.json"
  if grep -q 'secret output' "$BACKUP_VERIFY_STATE_DIR/latest.json"; then exit 1; fi
done
printf 'PASS: verifier receipts cover success, pull failure, invalid output and cleanup failure\n'
