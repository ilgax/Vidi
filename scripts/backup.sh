#!/bin/sh
set -e
BACKUP_DIR="./backups"
mkdir -p $BACKUP_DIR
TIMESTAMP=$(date +"%Y%m%d_%H%M%S")
FILENAME="$BACKUP_DIR/vidi_db_$TIMESTAMP.sql.gz"

docker compose exec -t postgres pg_dump -U ${POSTGRES_USER} -d ${POSTGRES_DB} | gzip > $FILENAME
echo "Backup saved to $FILENAME"
