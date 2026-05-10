#!/bin/bash
set -e

# Vidi Automated Backup Script (R2 / S3 Compatible)
# --------------------------------------------------

# Configuration (Loaded from environment)
TIMESTAMP=$(date +%Y-%m-%d_%H-%M-%S)
BACKUP_NAME="vidi_db_${TIMESTAMP}.sql.gz"
TEMP_DIR="/tmp/vidi_backups"

echo "[$(date)] Starting Vidi database backup..."

# Ensure temp directory exists
mkdir -p "${TEMP_DIR}"

# 1. Perform Postgres Dump
echo "[$(date)] Dumping database..."
PGPASSWORD="${POSTGRES_PASSWORD}" pg_dump -h "${POSTGRES_HOST:-postgres}" -U "${POSTGRES_USER}" "${POSTGRES_DB}" | gzip > "${TEMP_DIR}/${BACKUP_NAME}"

# 2. Upload to Cloudflare R2 via rclone
echo "[$(date)] Uploading to Cloudflare R2..."
rclone copy "${TEMP_DIR}/${BACKUP_NAME}" "vidi-r2:${R2_BUCKET_NAME}/backups/"

# 3. Cleanup local temp file
echo "[$(date)] Cleaning up..."
rm "${TEMP_DIR}/${BACKUP_NAME}"

# 4. Optional: Purge old backups from R2 (keep last 30 days)
# rclone delete --min-age 30d "vidi-r2:${R2_BUCKET_NAME}/backups/"

echo "[$(date)] Backup successful: ${BACKUP_NAME}"
