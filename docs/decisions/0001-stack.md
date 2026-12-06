# ADR 0001 — Stack and constraints

Date: 2026-12-05
Status: accepted

## Context

Relay must be pleasant to develop, high quality, self-hosted, and small enough to run on
a 256 MB Fly.io machine. The original brief required a single binary; the project owner
relaxed that requirement in favour of developer experience, while keeping deployment
simple.

Muse 1.3 Contributor was requested for UI collaboration but is not available in this
environment. The UI baseline is documented in `docs/02-ux.md` and can be iterated later.

## Decision

- **Go + `net/http`** for the server. Small RSS, fast start, no runtime.
- **modernc.org/sqlite** (pure Go) — no CGO, fast Docker builds, easy cross-compilation.
- **React 19 + TypeScript + Vite + Tailwind v4** for the client.
- **TanStack Query + react-router + IndexedDB (idb)** rather than a heavier state or
  data framework.
- **`go:embed` of `web/dist`** for production, Vite dev server with `/api` proxy for
  development. One artifact without slowing iteration.
- **No Redis/Postgres/separate worker.** SQLite is the queue.
- **Litestream v0.5.x** with explicit Tigris endpoint and separate credentials.
- **OpenPGP.js** for Vault; no custom crypto.
- **OpenRouter** as the model gateway; custom lightweight harness.

Rejected alternatives:

| Option | Why not |
|---|---|
| Node/Bun full-stack | Higher idle memory; 256 MB is tight with Litestream |
| Next.js | Server runtime and build weight for an SPA-shaped app |
| Postgres | Infrastructure the product explicitly avoids |
| Redis queue | SQLite jobs are sufficient for one instance |
| mattn/go-sqlite3 | CGO slows builds and complicates cross-compilation |
| Full shadcn/ui tree | Unused surface area; a small Dracula design system is leaner |
| Custom crypto | Never |

## Consequences

- One process, one volume, one DB, two buckets.
- 256 MB is viable at idle/small teams; document scaling to 512 MB.
- Frontend and backend can be developed independently.
- The binary is large-ish but deployment is trivial.
- If multi-machine is ever needed, SQLite must be replaced — explicitly out of scope.

## Follow-ups

- Revisit UI with Muse 1.3 when available; preserve requirements in `docs/02-ux.md`.
- Refresh Litestream pin and config against the current release during Phase 6.
- Add `govulncheck`/`npm audit` to CI.
