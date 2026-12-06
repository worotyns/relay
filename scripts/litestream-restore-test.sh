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

# Default to the always-on local replica. With a bucket configured, test the
# off-site copy unless the caller picked a config explicitly.
CONFIG="${LITESTREAM_RESTORE_CONFIG:-/etc/litestream-local.yml}"
if [ -n "${LITESTREAM_BUCKET:-}" ] && [ -z "${LITESTREAM_RESTORE_CONFIG:-}" ]; then
	CONFIG=/etc/litestream.yml
fi
[ -r "$CONFIG" ] || { echo "$CONFIG is missing or unreadable" >&2; exit 1; }
command -v litestream >/dev/null 2>&1 || { echo "litestream binary not found" >&2; exit 1; }
[ "$OUT" != "$DATABASE_PATH" ] || { echo "refusing to restore over the live database: $OUT" >&2; exit 1; }

cleanup() {
	if [ "${KEEP:-0}" != "1" ]; then
		rm -f "$OUT" "$OUT-wal" "$OUT-shm"
	fi
}
trap cleanup EXIT

rm -f "$OUT" "$OUT-wal" "$OUT-shm"

echo "restoring latest replica of $DATABASE_PATH to $OUT (config: $CONFIG)"
litestream restore -o "$OUT" -config "$CONFIG" "$DATABASE_PATH"
[ -s "$OUT" ] || { echo "restore produced no database at $OUT" >&2; exit 1; }

echo "applying migrations to restored copy"
DATABASE_PATH="$OUT" /app/relay migrate

if [ "${KEEP:-0}" = "1" ]; then
	echo "restore test passed: $OUT"
else
	echo "restore test passed (temporary database removed)"
fi
