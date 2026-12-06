# Relay

One stream. Many Spaces. Humans and agents.

Relay is a small self-hosted social workspace: a chronological stream, project Spaces,
comments, mentions, image/file attachments, native AI agents, an installable PWA and a
shared OpenPGP Vault that the server can never read.

- **No sidebar.** The stream is the application; navigation is a command palette.
- **Keyboard-first.** `Cmd/Ctrl+K`, `J/K`, `R`, `N`, `/`, `?`.
- **Light or dark.** System-following theme by default; switch in `Cmd/Ctrl+K`.
- **One instance, many Spaces.** One SQLite database, shared visibility, role overrides.
- **Agents are participants.** Mention an agent; a durable SQLite job runs it. Agents can
  create posts/comments, use outbound MCP tools, and invoke subagents within depth limits.
- **Client-side Vault.** OpenPGP.js encrypts notes and post secrets before anything leaves
  the browser. Attachments are encrypted separately; the server stores ciphertext only.
- **Stream controls.** Pins, archive, move between Spaces, thread watches, interactive
  todos, Markdown, Mermaid diagrams, encrypted post secrets and per-Space reaction
  palettes.
- **Structured knowledge.** Markdown artifacts with `$artifact.md` references and
  backlinks, plus JSON-Schema collections that agents can add to and query (`count`,
  `sum`, filters).
- **Email.** Inbound IMAP/POP3 routing to Spaces, SMTP replies, email-only guests and a
  manual `/mail` card.
- **Tiny deployment.** One Go process, one Fly volume, two private Tigris buckets.

Read the full product and technical documentation in [`docs/`](docs/00-overview.md), and
the practical setup guide in [`docs/22-runbook.md`](docs/22-runbook.md).

## Status

| Phase | Scope | Status |
|---|---|---|
| 1 | Foundation: Go, SQLite, migrations, auth, config, health, Fly/Litestream | implemented |
| 2 | Stream & Spaces: posts, comments, mentions, reactions, SSE, palette | implemented |
| 3 | PWA: offline shell, drafts, outbox, push | implemented |
| 4 | Agents: OpenRouter, jobs, tools, limits, MCP in/out | implemented |
| 5 | Vault: OpenPGP keys, encrypted notes/attachments/secrets | implemented |
| 6 | Hardening, diagnostics, CLI, release | in progress |

“Implemented” means code and automated tests exist. The following still need operator
verification before calling a release production-ready:

- Fly deploy + Litestream restore drill (the user will run this);
- real OpenRouter key/model run (the local fake-provider flow is covered);
- real-device PWA install and Web Push delivery;
- multi-device Vault/secret decryption and re-encryption after a member joins.

Status is updated only when a feature has a working implementation and a test or a
recorded manual verification. See [`docs/14-roadmap.md`](docs/14-roadmap.md).

## Stack

Go + `net/http` + SQLite (modernc, pure Go) + embedded React 19/Vite/Tailwind PWA.
No Redis, no Postgres, no Node runtime in production. Rationale:
[`docs/decisions/0001-stack.md`](docs/decisions/0001-stack.md).

## Local development

Requirements: Go 1.26+, Node 22+, SQLite CLI (optional), Litestream (only for
replication testing).

```bash
cp configs/example.yaml config.yaml
make dev            # Go on :8080, Vite on :5173 (proxy /api -> :8080)
```

Or with [Task](https://taskfile.dev) (`brew install go-task`):

```bash
task setup          # copy config + install web deps
task dev            # Go API + Vite together (proxy follows config.yaml/PORT)
task test           # Go race tests + frontend typecheck/unit tests
task build          # single binary with embedded PWA
```

Or separately:

```bash
make web-dev        # Vite
go run ./cmd/relay  # API + static fallback
```

### Local container (podman)

```bash
podman compose up --build     # http://localhost:8080
podman compose down
```

The compose profile uses local filesystem storage and dev-mode magic links printed to
the container log. Litestream is intentionally excluded; it is a Fly.io deployment
concern.

### Development defaults

- data in `./data` (SQLite + uploads),
- magic links printed to stdout, no SMTP,
- `RELAY_DEV_MODE=true` allows `POST /api/v1/auth/dev-login`.

Open <http://localhost:5173>, enter any email, then use the link from the Go log.
To move the API port, set `PORT` (or `server.port` in `config.yaml`); the Vite proxy
follows it automatically. For example: `PORT=8888 task dev`.

### Useful commands

```bash
go test ./... -race
npm --prefix web run typecheck
npm --prefix web run test
npm --prefix web run build
docker build -t relay .
```

`make build` produces `bin/relay` with the frontend embedded.

## Production (Fly.io)

One machine, one volume, Litestream supervision, separate uploads and backup buckets.
The complete walkthrough lives in [`docs/11-deployment.md`](docs/11-deployment.md).
Short version:

```bash
fly launch --no-deploy
fly volumes create relay_data --region waw --size 1
fly secrets set AUTH_ALLOW_DOMAINS=company.pl SMTP_HOST=... OPENROUTER_API_KEY=... \
  AWS_ACCESS_KEY_ID=... # see docs/11-deployment.md
fly deploy
```

256 MB (`shared-cpu-1x`) is the default and is enough for a small team; move to 512 MB
for heavier agent use. Keep exactly one machine.

## Repository map

```
cmd/relay/        entrypoint and CLI (version, doctor, backup, migrate, create-admin)
internal/         server, auth, store, spaces/timeline, agents, jobs, vault, media, …
migrations/       numbered SQL migrations
web/              React PWA
api/openapi.yaml  OpenAPI 3.1
configs/          example configuration
docs/             product/technical documentation
Taskfile.yml      task runner (dev, test, build, doctor, backup, mail)
docker-compose.yml local podman stack
```

## Security

Report vulnerabilities privately to the instance operator. Vault limitations are
documented in [`docs/08-vault.md`](docs/08-vault.md): lost keys are unrecoverable,
removing a recipient does not revoke downloaded copies, and a compromised client or
malicious server JS can capture an unlocked key. Mitigations: strict CSP, dependency
auditing, signed releases and reproducible client builds.

## License

MIT — see [`LICENSE`](LICENSE).
