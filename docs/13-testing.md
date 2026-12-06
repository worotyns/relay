# Testing and verification

Nothing is "done" without a test or a recorded manual verification.

## Backend (Go)

| Area | Cases |
|---|---|
| Auth | request-link always 202; allowlist domain/email; token expiry; single use; first user admin; CSRF required for cookie mutations; bearer exempt |
| Sessions | expiry, logout, hashed tokens, last_seen throttling |
| Spaces | shared visibility read; write denied for non-member/read-only; role overrides; archive read-only |
| Posts | create/edit/delete, markdown length limits, tag attach, cursor pagination, idempotent replay |
| Comments | deep nested replies; parent must be in the same post; permissions; soft delete tombstones |
| Mentions | resolution to users and agents; unresolved ignored; agent job created in same transaction; depth limit |
| Reactions | unique per user/emoji, toggle, counts |
| Media | MIME/size validation, random keys, auth required, orphan cleanup |
| Agent tools | schema validation, permission denial, Space write check, no Vault tool |
| Jobs | claim/lease, retry backoff, dead letter, recovery after simulated crash, idempotency |
| API tokens | scopes enforced, hashed at rest, revoked, last_used |
| Vault | metadata authorization, revision conflict, recipient fingerprint validation, no plaintext in responses/logs |
| SSE | auth required, event authorization, Last-Event-ID replay, no Vault payload |
| Health | `/healthz` always 200; `/readyz` 503 before migrations |

Run: `go test ./... -race`.

Tests are in `internal/server/server_test.go`; extend them for every permission change.

## Frontend (Vitest + Testing Library + Playwright smoke)

- Command palette: opens with ⌘K, filters, keyboard navigation, runs actions.
- Shortcuts: ignored in inputs, `G` sequences, `J/K`, `R`, `N`, `/`, `?`, `Esc`.
- Space switching persists and updates the stream query.
- Stream: renders posts/agents/tags/attachments, j/k selection, open thread.
- Composer: create post, draft restore, offline queue, idempotent replay.
- Comments: create, reply to replies, recursive display.
- Mobile layout: no horizontal scroll, touch targets, thread view back.
- PWA: manifest valid, SW registered, shell offline, install prompt action.
- Vault: key generation, encrypt/decrypt, wrong recipient fails, locked state, auto-lock.

Run: `npm run test`, `npm run test:e2e` (Playwright against a seeded instance).

## Vault crypto tests

Use fixture keys generated in the test:

- encrypt to 2 recipients, both decrypt;
- third key fails;
- revoked key excluded from new revisions;
- attachment encrypt/decrypt round trip;
- server response contains only ciphertext (assert plaintext absent).

## Deployment verification

Checklist for each release:

1. `docker build` succeeds and image starts with local storage + no SMTP (dev mode).
2. `fly deploy` to a staging app; `/healthz`, `/readyz` green.
3. Volume mounted at `/data`; DB file persists across `fly machine restart`.
4. Upload → download from Tigris; delete removes the object.
5. Create a post; wait for replication; restore to `/data/restore-test.db`; verify row.
6. Delete the local DB on a scratch volume, redeploy, verify restore + migrations.
7. SIGTERM: `fly apps restart`; no lost posts, no duplicate agent runs.
8. Magic link end-to-end with real SMTP.
9. Agent mention runs, survives a restart mid-queue.
10. Vault: two browsers, two keys, encrypt/decrypt, no plaintext in network tab.

Do not mark deployment done based on a Docker build alone.

## CI

- `go vet`, `go test -race`, `golangci-lint` (optional).
- `npm run lint`, `npm run typecheck`, `npm run test`, `npm run build`.
- OpenAPI route coverage check.
- `govulncheck` and `npm audit --omit=dev` (non-blocking report).
