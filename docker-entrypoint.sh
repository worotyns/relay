#!/bin/sh
# Relay container entrypoint.
#
# Sequence: prepare the /data volume, validate environment, optionally restore
# the Litestream replica, apply migrations, then exec the app (supervised by
# Litestream when LITESTREAM_BUCKET is set).
set -eu

umask 077

log() {
	printf '%s\n' "relay-entrypoint: $*" >&2
}

die() {
	log "ERROR: $*"
	exit 1
}

require_env() {
	eval "value=\${$1:-}"
	[ -n "$value" ] || die "required environment variable $1 is not set"
}

DATA_DIR="${DATA_DIR:-/data}"
DATA_DIR="${DATA_DIR%/}"
[ -n "$DATA_DIR" ] || DATA_DIR="/"
[ "$DATA_DIR" != "/" ] || die "DATA_DIR must not be /"

DATABASE_PATH="${DATABASE_PATH:-$DATA_DIR/relay.db}"
PORT="${PORT:-8080}"
STORAGE_DRIVER="${STORAGE_DRIVER:-local}"
export DATA_DIR DATABASE_PATH PORT STORAGE_DRIVER

case "$DATABASE_PATH" in
	"$DATA_DIR"/*) ;;
	*) die "DATABASE_PATH ($DATABASE_PATH) must be inside DATA_DIR ($DATA_DIR); the database must live on the persistent volume" ;;
esac

case "$PORT" in
	''|*[!0-9]*) die "PORT must be numeric (got '$PORT')" ;;
esac

DB_DIR=$(dirname "$DATABASE_PATH")

# A Fly volume is mounted root-owned. Prepare the mount as root, then drop to
# the unprivileged relay user for restore, migrations and the server itself.
if [ "$(id -u)" = "0" ]; then
	mkdir -p "$DATA_DIR" "$DATA_DIR/uploads" "$DATA_DIR/backups" "$DATA_DIR/backups/litestream" "$DB_DIR"
	chown relay:relay "$DATA_DIR" "$DATA_DIR/uploads" "$DATA_DIR/backups" "$DATA_DIR/backups/litestream"
	[ "$DB_DIR" = "$DATA_DIR" ] || chown relay:relay "$DB_DIR"
	if [ -f "$DATA_DIR/config.yaml" ]; then
		chown relay:relay "$DATA_DIR/config.yaml" || log "warning: could not change ownership of $DATA_DIR/config.yaml"
	fi
	for f in "$DATABASE_PATH" "$DATABASE_PATH-wal" "$DATABASE_PATH-shm"; do
		if [ -e "$f" ]; then
			chown relay:relay "$f"
		fi
	done
	HOME=/home/relay
	export HOME
	exec su-exec relay:relay "$0" "$@"
fi

mkdir -p "$DATA_DIR" "$DATA_DIR/uploads" "$DATA_DIR/backups" "$DATA_DIR/backups/litestream" "$DB_DIR"
[ -w "$DATA_DIR" ] || die "$DATA_DIR is not writable by uid $(id -u)"
[ -w "$DB_DIR" ] || die "$DB_DIR is not writable by uid $(id -u)"
[ -w "$DATA_DIR/uploads" ] || die "$DATA_DIR/uploads is not writable by uid $(id -u)"
[ -w "$DATA_DIR/backups" ] || die "$DATA_DIR/backups is not writable by uid $(id -u)"
[ -w "$DATA_DIR/backups/litestream" ] || die "$DATA_DIR/backups/litestream is not writable by uid $(id -u)"

if [ -z "${RELAY_CONFIG:-}" ] && [ "${RELAY_DEV_MODE:-}" != "true" ] &&
	[ "${RELAY_DEV_MODE:-}" != "1" ] &&
	[ "${AUTH_ALLOW_ALL:-}" != "true" ] &&
	[ -z "${AUTH_ALLOW_DOMAINS:-}" ] && [ -z "${AUTH_ALLOW_EMAILS:-}" ]; then
	log "warning: no RELAY_CONFIG and no AUTH_ALLOW_DOMAINS/AUTH_ALLOW_EMAILS; startup will fail the auth allowlist check"
fi
if [ -z "${RELAY_CONFIG:-}" ] && [ -f "$DATA_DIR/config.yaml" ]; then
	RELAY_CONFIG="$DATA_DIR/config.yaml"
	export RELAY_CONFIG
	log "using config file $RELAY_CONFIG"
fi
if [ -n "${RELAY_CONFIG:-}" ] && [ ! -f "$RELAY_CONFIG" ]; then
	die "RELAY_CONFIG ($RELAY_CONFIG) does not exist"
fi

case "$STORAGE_DRIVER" in
	local) ;;
	s3)
		require_env BUCKET_NAME
		require_env AWS_ENDPOINT_URL_S3
		require_env AWS_REGION
		require_env AWS_ACCESS_KEY_ID
		require_env AWS_SECRET_ACCESS_KEY
		;;
	*) die "STORAGE_DRIVER must be 'local' or 's3' (got '$STORAGE_DRIVER')" ;;
esac

# Litestream is always on: a local file replica in /data/backups/litestream
# protects against a damaged database file. S3/Tigris is layered on top when
# LITESTREAM_BUCKET is configured.
command -v litestream >/dev/null 2>&1 || die "litestream binary not found"
[ -r /etc/litestream-local.yml ] || die "/etc/litestream-local.yml is missing or unreadable"
if [ "$DATABASE_PATH" != "/data/relay.db" ]; then
	die "Litestream requires DATABASE_PATH=/data/relay.db (configs are fixed to that path); got $DATABASE_PATH"
fi
LITESTREAM_CONFIG=/etc/litestream-local.yml
if [ -n "${LITESTREAM_BUCKET:-}" ]; then
	require_env LITESTREAM_ACCESS_KEY_ID
	require_env LITESTREAM_SECRET_ACCESS_KEY
	[ -r /etc/litestream.yml ] || die "/etc/litestream.yml is missing or unreadable"
	LITESTREAM_CONFIG=/etc/litestream.yml
	if [ -n "${BUCKET_NAME:-}" ] && [ "$LITESTREAM_BUCKET" = "$BUCKET_NAME" ]; then
		die "LITESTREAM_BUCKET must be a separate bucket from BUCKET_NAME"
	fi
	if [ "${LITESTREAM_ACCESS_KEY_ID:-}" = "${AWS_ACCESS_KEY_ID:-}" ]; then
		log "warning: Litestream and uploads use the same access key; separate credentials are recommended"
	fi
fi
export LITESTREAM_CONFIG

if [ "$STORAGE_DRIVER" = "s3" ] || [ -n "${LITESTREAM_BUCKET:-}" ]; then
	require_env RELAY_BASE_URL
elif [ -z "${RELAY_BASE_URL:-}" ]; then
	log "warning: RELAY_BASE_URL is not set; the app will use its default"
fi

if [ ! -e "$DATABASE_PATH" ]; then
	if [ -n "${LITESTREAM_BUCKET:-}" ]; then
		log "database missing at $DATABASE_PATH; restoring from S3 replica"
		if ! litestream restore -if-db-not-exists -if-replica-exists \
			-config /etc/litestream.yml "$DATABASE_PATH"; then
			log "S3 restore did not complete"
		fi
	else
		log "database missing at $DATABASE_PATH; restoring from local replica"
		if ! litestream restore -if-db-not-exists -if-replica-exists \
			-config /etc/litestream-local.yml "$DATABASE_PATH"; then
			log "local restore did not complete"
		fi
	fi
	if [ -e "$DATABASE_PATH" ]; then
		log "restore complete"
	else
		log "no replica found; a new database will be created"
	fi
fi

log "applying migrations"
/app/relay migrate

export RELAY_SUPERVISED=litestream
log "starting relay under litestream supervision (local replica: $DATA_DIR/backups/litestream)"
exec litestream replicate -config "$LITESTREAM_CONFIG" -exec /app/relay
