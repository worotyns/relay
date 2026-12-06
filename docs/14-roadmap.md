# Roadmap

Each phase produces a runnable application and ends with tests, a build, a manual
verification and updated docs.

## Phase 1 — Foundation

Go server, config, SQLite + migrations, magic-link auth, sessions, first admin,
embedded React shell, health endpoints, local/S3 storage, Docker/Fly volume, Litestream
entrypoint.

**Done when:** Relay boots locally (`make dev`) and deploys to Fly; a user can log in;
`/readyz` reflects DB readiness.

## Phase 2 — Stream and Spaces

Spaces, visibility, roles, timeline, posts, comments, mentions, reactions, tags, media,
SSE, command palette, keyboard navigation, responsive stream-first UI, All Activity.

**Done when:** humans can hold a conversation in two Spaces, with mentions and images,
without a sidebar.

## Phase 3 — PWA

Manifest, icons, service worker, offline shell, IndexedDB drafts, outbox with
idempotency, timeline snapshots, Web Push, install flow.

**Done when:** installable on Android/iOS/desktop; drafts and queued posts survive a
reload offline and sync on reconnect.

## Phase 4 — Agent runtime

Agent users, OpenRouter client, durable jobs, workers, tool loop, mention triggers,
status/SSE, run history, limits, cancellation, MCP server.

**Done when:** mentioning an agent produces a comment; killing the process mid-queue
does not lose the job; tool permissions are enforced.

## Phase 5 — Shared Vault

Key generation/import/export, public key registry, client-side note encryption,
multi-recipient revisions, encrypted attachments, recipient management, audit events,
revocation/replacement, Vault UI.

**Done when:** two browsers exchange an encrypted note; the server and network tab never
contain plaintext; a third unregistered key cannot decrypt.

## Phase 6 — Hardening

Dracula polish, accessibility, performance, security audit, backups/restore docs, admin
diagnostics, CLI, OpenAPI, production deployment test, release packaging.

**Done when:** the Definition of Done in the original specification is fully satisfied
and verified on Fly.io.

## Current status

Tracked in `README.md` (status table) and updated after every milestone. Anything not
verified is marked "in progress", never "done".
