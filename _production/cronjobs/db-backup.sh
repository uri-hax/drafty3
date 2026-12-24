#!/bin/bash

# copies every db off this server each night. sqlite's .backup is safe while the server is running,
# which copying the files directly is not.
#
# BACKUP_DEST in /etc/drafty/backend.env is where the copies go, in any form rsync accepts, e.g.
# user@backup-host:/backups/drafty

# exit immediately if any command fails
set -e

DB_DIR="/vol/drafty3/backend/db"
LOCAL_DIR="/vol/drafty3-backups"
STAMP="$(date +%Y-%m-%d)"

set -a
source /etc/drafty/backend.env
set +a

if [ -z "$BACKUP_DEST" ]; then
  echo "BACKUP_DEST is not set. Aborting."
  exit 1
fi

mkdir -p "$LOCAL_DIR/$STAMP"

# everything in the db directory, old and new
for DB in "$DB_DIR"/*.db; do
  NAME="$(basename "$DB")"
  sqlite3 "$DB" ".backup '$LOCAL_DIR/$STAMP/$NAME'"

  # a copy that can't be read is worse than none, because you'd only find out when you needed it
  if [ "$(sqlite3 "$LOCAL_DIR/$STAMP/$NAME" 'PRAGMA integrity_check;')" != "ok" ]; then
    echo "Backup of $NAME failed its integrity check. Aborting."
    exit 1
  fi
  gzip -f "$LOCAL_DIR/$STAMP/$NAME"
done

rsync -a "$LOCAL_DIR/$STAMP" "$BACKUP_DEST/"

# keep two weeks on this server; the off-server copies are kept
find "$LOCAL_DIR" -mindepth 1 -maxdepth 1 -type d -mtime +14 -exec rm -rf {} +

echo "Backed up to $BACKUP_DEST/$STAMP"
