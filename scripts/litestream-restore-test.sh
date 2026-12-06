#!/bin/sh
# Restore the latest Litestream replica to a temporary path and verify that
# Relay can apply migrations to the restored database.
#
# Run inside the deployed container (for example via `fly ssh console`):
#   litestream-restore-test
#   KEEP=1 litestream-restore-test /data/restore-test.db
set -eu

umask 077

DATA_DIR="${DATA_DIR:-/data}"
DATA_DIR="${DATA_DIR%/}"
DATABASE_PATH="${DATABASE_PATH:-$DATA_DIR/relay.db}"
OUT="${1:-$DATA_DIR/restore-test.db}"

[ -n "${LITESTREAM_BUCKET:-}" ] || { echo "LITESTREAM_BUCKET is not set" >&2; exit 1; }
[ -r /etc/litestream.yml ] || { echo "/etc/litestream.yml is missing or unreadable" >&2; exit 1; }
command -v litestream >/dev/null 2>&1 || { echo "litestream binary not found" >&2; exit 1; }
[ "$OUT" != "$DATABASE_PATH" ] || { echo "refusing to restore over the live database: $OUT" >&2; exit 1; }

cleanup() {
	if [ "${KEEP:-0}" != "1" ]; then
		rm -f "$OUT" "$OUT-wal" "$OUT-shm"
	fi
}
trap cleanup EXIT

rm -f "$OUT" "$OUT-wal" "$OUT-shm"

echo "restoring latest replica of $DATABASE_PATH to $OUT"
litestream restore -o "$OUT" -config /etc/litestream.yml "$DATABASE_PATH"
[ -s "$OUT" ] || { echo "restore produced no database at $OUT" >&2; exit 1; }

echo "applying migrations to restored copy"
DATABASE_PATH="$OUT" /app/relay migrate

if [ "${KEEP:-0}" = "1" ]; then
	echo "restore test passed: $OUT"
else
	echo "restore test passed (temporary database removed)"
fi
