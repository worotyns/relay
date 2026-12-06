# Fly.io deployment

Default target: one Fly Machine, one volume, one SQLite database, two private Tigris
buckets (uploads, backups). Litestream supervises the app and replicates SQLite.

## Files

```
fly.toml
Dockerfile
docker-entrypoint.sh
litestream.yml
configs/fly.example.yaml
```

## Create the app

```bash
fly auth login
fly launch --no-deploy --copy-config --name relay
fly volumes create relay_data --region waw --size 1
```

`fly.toml` defaults (see repository):

```toml
app = "relay"
primary_region = "waw"

[build]
  dockerfile = "Dockerfile"

[env]
  PORT = "8080"
  DATA_DIR = "/data"
  DATABASE_PATH = "/data/relay.db"
  STORAGE_DRIVER = "s3"
  GOMEMLIMIT = "180MiB"
  GOGC = "50"

[mounts]
  source = "relay_data"
  destination = "/data"

[http_service]
  internal_port = 8080
  force_https = true
  auto_stop_machines = "off"
  auto_start_machines = true
  min_machines_running = 1

[[vm]]
  size = "shared-cpu-1x"
  memory = "256mb"
```

256 MB is the floor and is enough for a small team with agents idle or lightly used.
Bump to 512 MB (`fly scale memory 512`) when running several concurrent agent runs,
large attachments or heavy SSE fan-out. CPU can be raised independently
(`fly scale vm shared-cpu-2x`), but keep **one machine**: multi-machine SQLite writes
are unsupported.

## Tigris buckets

Create two private buckets — one for uploads, one for database replication:

```bash
fly storage create --name relay-uploads
fly storage create --name relay-backups
```

Tigris on Fly exposes S3-compatible credentials. Verify the resulting names and keys;
do not assume the two buckets share credentials.

## Secrets

```bash
fly secrets set \
  AWS_ACCESS_KEY_ID=... \
  AWS_SECRET_ACCESS_KEY=... \
  AWS_ENDPOINT_URL_S3=https://fly.storage.tigris.dev \
  AWS_REGION=auto \
  BUCKET_NAME=relay-uploads \
  LITESTREAM_BUCKET=relay-backups \
  LITESTREAM_ACCESS_KEY_ID=... \
  LITESTREAM_SECRET_ACCESS_KEY=... \
  SMTP_HOST=... SMTP_PORT=587 SMTP_USERNAME=... SMTP_PASSWORD=... \
  SMTP_FROM=relay@example.com \
  AUTH_ALLOW_DOMAINS=company.pl \
  OPENROUTER_API_KEY=... \
  VAPID_PUBLIC_KEY=... VAPID_PRIVATE_KEY=... \
  RELAY_BASE_URL=https://relay.example.com
```

- Litestream gets its **own** endpoint and credentials. `AWS_ENDPOINT_URL_S3` does not
  configure Litestream.
- Never commit secrets. `configs/fly.example.yaml` shows the YAML equivalents using
  `${VAR}` placeholders.
- `AUTH_ALLOW_DOMAINS` / `AUTH_ALLOW_EMAILS` are comma-separated env overrides for the
  magic-link allowlist; use them instead of shipping a config file. `AUTH_ALLOW_ALL=true`
  opens registration to any email and should only be used temporarily.
- Alternatively mount a config at `/data/config.yaml`; the entrypoint picks it up
  automatically when `RELAY_CONFIG` is unset.

## Docker image

Multi-stage:

1. `node:24-alpine` builds the Vite app.
2. `golang:1.25-alpine` builds the Go binary with `-trimpath -ldflags="-s -w"` and
   embeds `web/dist`.
3. Runtime `alpine` (or `gcr.io/distroless/static`) with the binary, CA certs,
   `litestream` (pinned release, e.g. **v0.5.9**), `litestream.yml`, entrypoint.

Pin the Litestream release and verify the config syntax against it:

```bash
litestream version
litestream restore -help
```

## Litestream config

```yaml
dbs:
  - path: /data/relay.db
    replica:
      type: s3
      bucket: ${LITESTREAM_BUCKET}
      path: relay/database
      endpoint: https://fly.storage.tigris.dev
      region: auto
      access-key-id: ${LITESTREAM_ACCESS_KEY_ID}
      secret-access-key: ${LITESTREAM_SECRET_ACCESS_KEY}
      sync-interval: 1s
```

## Startup sequence

`docker-entrypoint.sh`:

1. Create `/data`, `/data/uploads`, `/data/backups`.
2. Verify required env (fail fast with a readable message).
3. If `/data/relay.db` is missing:
   `litestream restore -if-db-not-exists -if-replica-exists -config /etc/litestream.yml /data/relay.db`
4. Run `relay migrate` (idempotent) only when a local database exists after restore.
5. `exec litestream replicate -config /etc/litestream.yml -exec /app/relay`
   (Litestream supervises the app; the app does **not** replicate itself).
6. Litestream forwards SIGTERM; Relay drains HTTP, stops workers, checkpoints WAL.

Important: when no replica exists, step 3 exits 0 and the app initializes a fresh
database via migrations. When the volume is lost but the replica exists, the database is
restored before the app starts.

## Deploy

```bash
fly deploy
fly logs
fly status
curl https://relay.example.com/healthz
curl https://relay.example.com/readyz
```

## First admin

1. Set `auth.allow.emails` (or a domain) to include the first user.
2. Ensure SMTP works (`relay doctor`).
3. Request a magic link for that email; the first verified user becomes Instance Admin.
4. Create Spaces/agents from the command palette.

If SMTP is not ready, use a one-off `relay create-admin --email …` shell on the machine
(does not bypass verification; it prints a single-use login link).

## Domain and TLS

```bash
fly certs add relay.example.com
# add the returned DNS records at your provider
fly certs show relay.example.com
```

Set `RELAY_BASE_URL` to the final HTTPS origin; magic links and cookie security depend
on it.

## Verify replication

```bash
fly ssh console -C "litestream snapshots -config /etc/litestream.yml /data/relay.db"
fly ssh console -C "litestream generations -config /etc/litestream.yml /data/relay.db"
```

Then test a restore into a temp path:

```bash
fly ssh console -C "litestream restore -o /data/restore-test.db -config /etc/litestream.yml /data/relay.db"
fly ssh console -C "sqlite3 /data/restore-test.db 'select count(*) from posts;'"
fly ssh console -C "rm /data/restore-test.db"
```

## Recovery scenarios

| Scenario | Action |
|---|---|
| Machine restart | Volume persists; entrypoint finds DB, migrations no-op, replicate resumes |
| Missing local DB on existing volume | restore from latest replica, then migrate |
| Volume lost | create a new volume; deploy; entrypoint restores latest replica |
| Interrupted deploy | Fly keeps the old machine until the new one is healthy; check `fly releases` |
| Failed replication | `/readyz` stays green (transient provider failure must not restart the app); check diagnostics and Litestream logs |

Document that replication is **not** a backup strategy on its own. Keep independent
retention for both the backup bucket and the uploads bucket.

## Updating

```bash
git pull
fly deploy
fly logs
```

Migrations run at startup inside the entrypoint; they are forward-only. Take a
`relay backup` before risky upgrades. Roll back with `fly releases` + `fly deploy --image`.

## Scaling

- Keep `min_machines_running = 1` and `auto_stop_machines = "off"` for SSE and workers.
- Single machine mandatory while SQLite is the source of truth.
- Increase memory first (`fly scale memory 512`), then CPU.
