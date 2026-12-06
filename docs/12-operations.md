# Operations, diagnostics and CLI

## CLI

The same binary exposes subcommands:

```bash
relay                      # run the server
relay version              # version, commit, build date
relay migrate              # apply pending migrations and exit
relay doctor               # validate configuration and dependencies
relay backup [--out DIR]   # VACUUM INTO a timestamped backup, optional upload
relay create-admin --email # print a single-use magic link (no SMTP needed)
```

`relay doctor` checks, without printing secrets:

- config file parses, required values present, `base_url` is https in production;
- data directory writable; SQLite opens, pragmas applied, migration status;
- storage driver reachable (bucket head/round-trip for S3, directory write for local);
- SMTP connection + STARTTLS where configured (no send);
- OpenRouter reachable (`GET /api/v1/models` with the key);
- Litestream config present and syntactically valid (binary version check);
- VAPID key pair valid (public/private match).

Exit code 0 when all critical checks pass, 1 otherwise; warnings do not fail the run.

## Admin diagnostics

`GET /api/v1/admin/diagnostics` (Instance Admin):

```json
{
  "version": "0.3.0",
  "commit": "abc1234",
  "database": { "ok": true, "path": "/data/relay.db", "size_bytes": 41234432, "wal_bytes": 1048576, "migrations": 12 },
  "storage": { "driver": "s3", "ok": true, "bucket": "relay-uploads", "latency_ms": 42 },
  "smtp": { "configured": true, "ok": true },
  "openrouter": { "configured": true, "ok": true },
  "workers": { "agent_running": 1, "agent_concurrency": 2, "queued": 3, "running": 1, "dead": 0, "oldest_queued_seconds": 12 },
  "replication": { "supervised": true, "last_sync": "2026-12-05T12:00:00Z", "lag_seconds": 1 },
  "errors": [ { "at": "…", "component": "agent", "code": "provider_timeout", "count": 1 } ]
}
```

- External checks are cached for 60 s and have short timeouts; a provider outage must not
  fail readiness or restart the machine.
- `/healthz` is process-only. `/readyz` checks SQLite and migrations, **not** SMTP,
  Tigris or OpenRouter.

## Logging

- Structured JSON to stdout (`log/slog`), level from `LOG_LEVEL`.
- Request log: method, path, status, duration, request id; no bodies.
- Redaction list: `authorization`, `cookie`, `set-cookie`, `token`, `password`,
  `secret`, `api_key`, `encrypted_payload`, `private_key`.
- Agent logs include `run_id`/`agent_id`, never full prompts at info level.
- Vault routes log only IDs and sizes.

## Metrics (minimal)

No Prometheus stack in v0.3. Diagnostics expose queue depth, run counts and replication
lag; Litestream logs go to stdout. This keeps the 256 MB budget and the single-process
model.

## Backups

- Without `LITESTREAM_BUCKET`, Litestream continuously replicates to the local file
  replica at `/data/backups/litestream` (72h retention). With a bucket, it replicates
  to S3/Tigris instead (v0.5 supports one replica per database).
- Independently, the app runs `VACUUM INTO` every `backups.interval_minutes` (default
  60), writes `/data/backups/relay-<timestamp>.db` and prunes older than
  `backups.keep` (default 14). `relay backup` runs the same snapshot on demand.
- The local snapshots and local Litestream replica share the volume: they protect
  against a damaged database file, not against losing the volume. Only S3/Tigris is
  off-site.
- Uploads live in Tigris: enable bucket versioning + lifecycle retention.
- Test a restore quarterly: restore to a temp path, run migrations, count rows.

## Cleanup worker

Runs hourly:

- deletes orphaned media older than 24 h;
- prunes events > 7 days, idempotency keys > 24 h, expired login tokens, completed jobs
  > 7 days, agent run events > 30 days, per-run debug logs in `data/logs/` > 30 days;
- checkpoints WAL (`PRAGMA wal_checkpoint(TRUNCATE)`) when idle;
- expires stale sessions.

## Graceful shutdown

On SIGTERM/SIGINT:

1. `/readyz` starts returning 503.
2. HTTP server `Shutdown` with 10 s timeout.
3. Workers stop claiming; in-flight agent runs get 5 s to finish or are requeued.
4. SSE connections close.
5. WAL checkpoint (truncate if possible).
6. Exit 0; Litestream flushes its final sync.

## Troubleshooting

| Symptom | Check |
|---|---|
| 502 on Fly | machine health, `fly logs`, port 8080, `fly checks list` |
| Magic link never arrives | SMTP secrets, `relay doctor`, spam, allowlist |
| Uploads fail | bucket name/endpoint/region, credentials, size/MIME limit |
| DB restored empty | replica path/generation, `litestream generations`, restore logs |
| Agents stuck queued | worker count, job `last_error`, OpenRouter key, cost limits |
| SSE disconnects | Fly proxy idle timeout is defeated by 20 s heartbeat; check auth cookies |
