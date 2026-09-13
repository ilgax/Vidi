#!/usr/bin/env bash
set -Eeuo pipefail
umask 077

# Keep only a positive, non-secret receipt outside the disposable restore volume.
# A previous successful receipt survives failed and interrupted later attempts.
state_dir=${BACKUP_VERIFY_STATE_DIR:-/var/lib/vidi-backup-verifier}
command -v jq >/dev/null || { printf 'jq is required for verifier receipts\n' >&2; exit 1; }
install -d -m 700 "$state_dir"
started=$(date -u +%s)
stage=initializing
report='null'

write_receipt() {
    local status=$1 code=$2 completed=$3 temporary
    temporary=$(mktemp "$state_dir/receipt.XXXXXX")
    jq -cn --arg status "$status" --arg stage "$stage" --argjson started "$started" \
        --argjson completed "$completed" --argjson code "$code" --argjson report "$report" \
        '{status:$status,stage:$stage,started_at:$started,completed_at:$completed,exit_code:$code,report:$report}' > "$temporary"
    mv -f "$temporary" "$state_dir/latest.json"
    if [ "$status" = succeeded ]; then
        temporary=$(mktemp "$state_dir/success.XXXXXX")
        cp "$state_dir/latest.json" "$temporary"
        mv -f "$temporary" "$state_dir/last-success.json"
    fi
}

set_stage() {
    stage=$1
    write_receipt running 0 null
}

compose_file=${BACKUP_VERIFY_COMPOSE_FILE:-/opt/vidi/deploy/backup-verifier.compose.yml}
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=load-deployed-image-tag.sh
# shellcheck disable=SC1091
source "$script_dir/load-deployed-image-tag.sh"
load_deployed_image_tag

compose() {
    docker compose --env-file "$VIDI_DEPLOYMENT_ENV_FILE" -f "$compose_file" "$@"
}

finish() {
    local code=$? status=failed
    trap - EXIT
    if ! compose down --volumes --remove-orphans >/dev/null 2>&1; then
        code=1
        stage=cleanup
    fi
    if [ "$code" = 0 ]; then status=succeeded; stage=complete; fi
    write_receipt "$status" "$code" "$(date -u +%s)"
    exit "$code"
}
trap finish EXIT
write_receipt running 0 null

set_stage pull
compose pull backup-materialize backup-verifier verifier-db
set_stage materialize
compose run --rm --no-deps backup-materialize
set_stage start_database
compose up --no-deps --detach --wait verifier-db
set_stage validate_database
candidate=$(compose run --rm --no-deps backup-verifier verify-restored --output-dir /restore-output --report-json)
# Never copy arbitrary container output into the public status file.
if ! clean_report=$(jq -ce '
    select(type == "object" and .database_checks == "passed") |
    {snapshot_key, snapshot_created_at, release, schema, database_checks}' <<<"$candidate"); then
    exit 1
fi
report=$clean_report
