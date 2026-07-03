#!/bin/bash
set -eo pipefail

# Vidi Automated Backup Script (R2 / S3 Compatible)
# --------------------------------------------------

# Configuration (Loaded from environment)
TIMESTAMP=$(date +%Y-%m-%d_%H-%M-%S)
BACKUP_NAME="vidi_db_${TIMESTAMP}.sql.gz"
TEMP_DIR="/tmp/vidi_backups"

# Cleanup temp directory on exit (covers success, error, and signal-based termination)
trap 'rm -rf "${TEMP_DIR}"' EXIT

echo "[$(date)] Starting Vidi database backup..."

# Ensure temp directory exists
mkdir -p "${TEMP_DIR}"

# 1. Perform Postgres Dump
echo "[$(date)] Dumping database..."
export PGPASSWORD="${POSTGRES_PASSWORD}"
pg_dump -h "${POSTGRES_HOST:-postgres}" -U "${POSTGRES_USER}" "${POSTGRES_DB}" | gzip > "${TEMP_DIR}/${BACKUP_NAME}"

# 2. Upload to Cloudflare R2 via rclone (using env vars instead of config file)
echo "[$(date)] Uploading to Cloudflare R2..."
export RCLONE_CONFIG_VIDI_R2_TYPE=s3
export RCLONE_CONFIG_VIDI_R2_PROVIDER=Cloudflare
export RCLONE_CONFIG_VIDI_R2_ACCESS_KEY_ID="${R2_ACCESS_KEY_ID}"
export RCLONE_CONFIG_VIDI_R2_SECRET_ACCESS_KEY="${R2_SECRET_ACCESS_KEY}"
export RCLONE_CONFIG_VIDI_R2_ENDPOINT="${R2_ENDPOINT}"
export RCLONE_CONFIG_VIDI_R2_ACL=private

rclone copy "${TEMP_DIR}/${BACKUP_NAME}" "vidi-r2:${R2_BUCKET_NAME}/backups/"

# 3. Verify the upload succeeded before deleting the local backup
echo "[$(date)] Verifying upload..."
rclone check "${TEMP_DIR}/${BACKUP_NAME}" "vidi-r2:${R2_BUCKET_NAME}/backups/${BACKUP_NAME}" --download

# 4. Cleanup local temp file (only reached if verification passed)
echo "[$(date)] Upload verified, cleaning up..."
rm "${TEMP_DIR}/${BACKUP_NAME}"

# 5. Prune backups older than 7 days from R2
echo "[$(date)] Pruning backups older than 7 days..."
rclone delete "vidi-r2:${R2_BUCKET_NAME}/backups/" --min-age 7d || echo "[$(date)] WARNING: prune failed, continuing"

echo "[$(date)] Backup successful: ${BACKUP_NAME}"
