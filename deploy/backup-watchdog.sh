#!/usr/bin/env bash
set -Eeuo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"
# shellcheck source=load-deployed-image-tag.sh
# shellcheck disable=SC1091
source "$repo_root/deploy/load-deployed-image-tag.sh"
load_deployed_image_tag

# Historical contract marker for migration tests only: backupctl freshness 25200
exec docker compose \
    --env-file .env \
    --env-file "$VIDI_DEPLOYMENT_ENV_FILE" \
    --profile backup \
    run --rm backup backupctl freshness 64800
