# Architecture

## Shape

```
                    ┌──────────────────────────────┐
   Browser / PWA ──▶│  Go process (single instance) │──▶ Tigris (uploads, private)
   Agents / MCP  ──▶│                              │──▶ OpenRouter
   SMTP          ◀──│  HTTP · SSE · workers · jobs │──▶ SMTP
                    └──────────────┬───────────────┘
                                   │
                          /data/relay.db (SQLite WAL)
                                   │
                          Litestream ──▶ Tigris (backups bucket)
```

- One Go process serves the API, the embedded React app, SSE and background workers.
- One SQLite database per instance. Spaces are rows, not databases.
- One active machine. No multi-machine SQLite writes.
- Uploads go through a `storage.Store` interface: local filesystem in development,
  private Tigris bucket in production.
- Litestream runs as a supervisor around the app in production (`replicate -exec`),
  restoring before the app starts.

## Runtime components

| Component | Package | Responsibility |
|---|---|---|
| HTTP API | `internal/server` | routing, middleware, request/response helpers |
| Auth | `internal/auth` | magic links, sessions, API tokens, CSRF, rate limits |
| Spaces | `internal/spaces` | spaces, members, roles |
| Timeline | `internal/timeline` | posts, tags, cursor pagination |
| Comments | `internal/comments` | recursive threads, reactions |
| Mentions | `internal/mentions` | `@username` resolution and notification fan-out |
| Media | `internal/media` | upload validation, attachment lifecycle |
| Storage | `internal/storage` | local + S3/Tigris drivers, presigning |
| Vault | `internal/vault` | ciphertext, recipients, revisions, audit |
| Agents | `internal/agents` | agent definitions, run orchestration |
| Runtime | `internal/runtime` | OpenRouter client, tool loop, limits |
| Jobs | `internal/jobs` | durable queue, leases, retries, dead letters |
| Events | `internal/events` | persisted events + SSE hub |
| Notifications | `internal/notifications` | Web Push, SMTP |
| Config | `internal/config` | YAML + env, validation |
| Database | `internal/database` | connection, pragmas, migrations |

Packages are created only when they carry real code.

## Stack choices

### Backend

- **Go 1.26+**, standard `net/http` with method-and-path patterns (`GET /api/v1/posts/{id}`).
  No router dependency needed; less to audit.
- **SQLite** via `modernc.org/sqlite` (pure Go, no CGO). Keeps Docker builds fast and
  cross-compilation trivial. WAL, `foreign_keys=ON`, `busy_timeout=5000`,
  `synchronous=NORMAL`.
- **aws-sdk-go-v2** for Tigris (S3-compatible) uploads and presigned URLs.
- **gopkg.in/yaml.v3** for configuration.
- `webpush-go` for VAPID push; `x/crypto` for token hashing primitives.
- No Redis, no Postgres, no separate worker process.

### Frontend

- **React 19 + TypeScript + Vite**.
- **Tailwind CSS v4** with a small Dracula token layer; hand-built primitives instead of
  a heavy component kit. `cmdk` only for the command palette, `lucide-react` for icons.
- **TanStack Query** for server state; **react-router** for routes; **IndexedDB (idb)**
  for drafts, outbox and local Vault keys.
- **vite-plugin-pwa** (Workbox) for manifest, precache and explicit runtime caching.
- **OpenPGP.js** for all Vault cryptography, loaded lazily in the Vault route.
- **react-markdown + remark-gfm** for rendering; raw HTML is never enabled.

### Why a single binary still

`go:embed` of `web/dist` keeps production deployment to one artifact and one process.
Development is unaffected: Vite dev server proxies `/api` to Go, `make dev` runs both.
This satisfies the single-binary goal without slowing iteration.

## Memory budget (256 MB Fly machine)

Target steady state at idle:

| Part | Approx RSS |
|---|---|
| Go server + SQLite cache | 40–70 MB |
| Litestream supervisor | 25–40 MB |
| GOMEMLIMIT headroom | rest |

Rules that keep it small:

- `GOMEMLIMIT=180MiB`, `GOGC=50` in production.
- SQLite `cache_size=-8000` (8 MB), `mmap_size=67108864` (64 MB virtual).
- No image processing server-side; no in-memory upload buffering above 8 MB.
- Agent concurrency default 2 and per-run token/tool limits.
- Frontend is static files; the service worker does the caching.

`fly.toml` defaults to 256 MB. Bump to 512 MB when running multiple agents or
large streams; see [11-deployment.md](11-deployment.md).

## Request lifecycle

1. Middleware: request ID → security headers → rate limit → auth (session or bearer)
   → CSRF (cookie-auth mutations) → route handler.
2. Handler validates input, calls a service, writes a short transaction.
3. Domain events are written to `events` inside the same transaction where practical.
4. After commit, the event dispatcher publishes to SSE subscribers and enqueues jobs.
5. Workers claim jobs with `UPDATE … RETURNING`, lease them, execute idempotently,
   then mark done/failed with exponential backoff.

## Directory layout

```
cmd/relay/            main, CLI subcommands
internal/…            one package per bounded concern
migrations/           embedded, numbered SQL migrations
web/                  React app (Vite)
configs/              example configs
api/openapi.yaml      OpenAPI 3.1 contract
docs/                 this documentation
fly.toml Dockerfile docker-entrypoint.sh litestream.yml Makefile
```

## Non-goals enforced by design

- No server-side Vault decryption path exists.
- No shell/filesystem tools for agents.
- No audio modules or dependencies.
- No per-Space database.
- No permanent navigation rail.
