# REST API

Base path `/api/v1`. JSON in, JSON out, UTF-8. OpenAPI 3.1 at `/api/openapi.json`,
rendered docs at `/api/docs`.

## Authentication

- **PWA:** HttpOnly session cookie `relay_session` plus a readable `relay_csrf` cookie.
  Mutating requests with cookie auth must send `X-CSRF-Token` matching the CSRF cookie.
- **Integrations/agents:** `Authorization: Bearer <token>`. Bearer requests are exempt
  from CSRF and carry explicit scopes. Tokens are created at `POST /api/v1/tokens` and
  the raw value is shown once.

Errors use one shape:

```json
{
  "error": {
    "code": "forbidden",
    "message": "You do not have write access to this Space.",
    "request_id": "req_01J..."
  }
}
```

Codes: `bad_request`, `unauthorized`, `forbidden`, `not_found`, `conflict`,
`rate_limited`, `validation_failed`, `internal`. Validation adds
`fields: [{"field": "content", "message": "required"}]`.

## Conventions

- IDs are UUIDv7 strings.
- Timestamps are RFC3339 UTC with milliseconds.
- Lists use cursor pagination: `?limit=30&cursor=<opaque>`; responses include
  `{"items": [...], "next_cursor": "…" | null}`.
- Mutations accept `Idempotency-Key`; replays return the stored response.
- Rate limits: auth endpoints 5/min per IP+email, general API 300/min per user.
  `429` includes `Retry-After`.
- Deleted resources are returned as tombstones where threads need them.

## Auth

```http
POST /auth/request-link     { "email": "a@b.c" }        → 202 (always, no enumeration)
POST /auth/verify           { "token": "…" }            → 200 + session cookies
POST /auth/logout                                       → 204
GET  /auth/me                                           → { user, spaces, csrf_token }
POST /auth/dev-login        { "email": "…" }            → dev only, 404 in production
GET  /auth/config                                       → { dev_mode, vapid_public_key, version }
```

`request-link` sends a magic link to `${base_url}/auth/verify?token=…`. In development
with SMTP disabled, the link is logged and returned only when
`RELAY_DEV_MODE=true` (never in production).

## Users and keys

```http
GET    /users/:username
PATCH  /me                         { display_name, username, avatar_media_id }
GET    /keys                       → own public keys
POST   /keys                       { public_key_armored, label }
DELETE /keys/:id                   → revoke
GET    /users/:username/keys       → public keys for Vault recipients

GET    /tokens                     → own API tokens (no hashes)
POST   /tokens                     { name, scopes, expires_days } → raw token once
DELETE /tokens/:id                 → revoke
```

## Spaces

```http
GET    /spaces                          → all non-archived (readable by all)
POST   /spaces                          { slug, name, description }
GET    /spaces/:slug
PATCH  /spaces/:slug                    { name, description, archived, reaction_emojis }
GET    /spaces/:slug/members
POST   /spaces/:slug/members            { username, role }
PATCH  /spaces/:slug/members/:username  { role }
DELETE /spaces/:slug/members/:username
GET    /spaces/:slug/agents
POST   /spaces/:slug/agents             { agent_id, enabled, tool_permissions }
```

## Timeline

```http
GET    /spaces/:slug/posts?limit&cursor&tag
POST   /spaces/:slug/posts              { content, attachment_ids, tag_slugs }
GET    /spaces/:slug/pinned             → pinned posts, newest pin first
POST   /posts/:id/archive
DELETE /posts/:id/archive                → hide/restore without deleting
GET    /spaces/:slug/posts?archived=1    → archived posts only
GET    /all/posts?limit&cursor          → aggregated across readable Spaces

GET    /posts/:id
PATCH  /posts/:id                       { content }
DELETE /posts/:id

POST   /posts/:id/pin
DELETE /posts/:id/pin                   → Space admin / instance admin
POST   /posts/:id/watch
DELETE /posts/:id/watch                 → push notifications for replies
POST   /posts/:id/tasks/:index/toggle   → flip the Nth Markdown task checkbox
POST   /posts/:id/attachments           { attachment_ids } → attach uploads to an existing post
DELETE /posts/:id/attachments/:attachment_id
POST   /posts/:id/secrets               { encrypted_payload, recipients }
GET    /secrets/:id                     → ciphertext, Vault members only
DELETE /secrets/:id

GET    /posts/:id/comments
POST   /posts/:id/comments              { content, parent_id?, attachment_ids? }
PATCH  /comments/:id
DELETE /comments/:id

POST   /posts/:id/reactions             { emoji }
DELETE /posts/:id/reactions/:reaction_id
POST   /comments/:id/reactions          { emoji }
DELETE /comments/:id/reactions/:reaction_id
```

Post object:

```json
{
  "id": "0193…",
  "space": { "id": "…", "slug": "general", "name": "General" },
  "author": { "id": "…", "username": "mira", "display_name": "Mira", "user_type": "human", "avatar_url": null },
  "content": "Hello @research-agent",
  "tags": [{"slug": "backend", "name": "backend"}],
  "attachments": [{"id": "…", "filename": "shot.png", "mime_type": "image/png", "size_bytes": 1234, "url": "/api/v1/media/…"}],
  "reactions": [{"emoji": "heart", "count": 3, "reacted": true}],
  "comment_count": 2,
  "mentions": [{"username": "research-agent", "user_id": "…"}],
  "agent_run": { "id": "…", "status": "completed", "cost_usd": 0.004 },
  "created_at": "2026-12-05T12:00:00.000Z",
  "updated_at": "…",
  "deleted_at": null
}
```

`GET /posts/:id` returns `{ post, comments, watching }`: the post plus its top-level
comments with recursive replies, reactions and authors, in one round trip. Task
toggles are allowed for the author, Space admins and instance admins.

## Agents

```http
GET    /agents
POST   /agents                    { username, display_name, provider, model, system_prompt, config, mcp_servers }
GET    /mcp-servers               → configured outbound MCP ids/names (Instance Admin)
GET    /agents/:id
PATCH  /agents/:id
POST   /agents/:id/invoke         { space_slug, prompt, post_id? }
GET    /agent-runs/:id
GET    /agent-runs/:id/log             → raw append-only run log (Instance Admin)
POST   /agent-runs/:id/cancel
POST   /agent-runs/:id/retry           → new queued run from a failed/cancelled one
GET    /agents/:id/runs?limit&cursor
```

Agent creation requires Instance Admin. Creating an agent creates a `users` row with
`user_type='agent'` in the same transaction.

## Vault

```http
GET    /spaces/:slug/vault/notes?limit&cursor
POST   /spaces/:slug/vault/notes        { encrypted_payload, recipients, metadata }
GET    /vault/notes/:id                 → metadata + revisions
PUT    /vault/notes/:id                 { encrypted_payload, recipients, base_revision }
DELETE /vault/notes/:id

POST   /vault/notes/:id/attachments     { encrypted_blob (multipart), filename_ciphertext }
GET    /vault/attachments/:id           → ciphertext stream, auth required
```

The server never receives plaintext, private keys, passphrases or filenames. It
validates shape and size only.

## Media

```http
POST   /media            multipart "file" → { id, filename, mime_type, size_bytes, url }
GET    /media/:id        authenticated stream (inline for images)
DELETE /media/:id        owner or Instance Admin
```

Uploads are capped at 8 MB by default (`MEDIA_MAX_BYTES`), MIME allowlist:
`image/png`, `image/jpeg`, `image/gif`, `image/webp`, `application/pdf`, `text/plain`,
`text/markdown`, `application/zip`. Media not attached to a post within 24 h is
cleaned up.

## Realtime

```http
GET /events/stream      text/event-stream; auth required
```

See [05-realtime.md](05-realtime.md).

## Push

```http
GET    /push/key                 → { public_key }
POST   /push/subscribe           { endpoint, keys: { p256dh, auth } }
DELETE /push/subscribe           { endpoint }
GET    /notifications/preferences
PATCH  /notifications/preferences
```

## Admin

```http
GET  /admin/diagnostics          Instance Admin only
GET  /admin/diagnostics/litestream
POST /admin/backup               trigger an out-of-band SQLite backup
```

Diagnostics never include secrets.

## Health

```http
GET /healthz     process alive
GET /readyz      database initialized and migrations applied
```

## MCP

`POST /mcp` implements MCP Streamable HTTP (JSON-RPC 2.0) with bearer auth:
`initialize`, `tools/list`, `tools/call`, `ping`. See [07-agents.md](07-agents.md).

## OpenAPI

`api/openapi.yaml` is the contract of record. `GET /api/openapi.json` serves the
embedded document. CI checks that every registered route appears in the spec.
