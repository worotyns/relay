# Relay runbook — configure, run, test

This is the practical checklist for a local instance and a Fly.io deployment.

## 1. Requirements

- Go 1.26+
- Node 22+ (frontend build/dev)
- Task (optional but recommended): `brew install go-task`
- Podman (optional, local container)
- An OpenRouter key for agents
- SMTP credentials for magic links and email
- IMAP mailbox (inbound email), SMTP (outbound)
- VAPID keys for Web Push (optional)

## 2. Local configuration

```bash
cd relay
cp configs/example.yaml config.yaml
cp .env.example .env
```

Edit `.env`:

```dotenv
OPENROUTER_API_KEY=sk-or-...
EXA_API_KEY=...                 # if the example Exa MCP server is used
SMTP_HOST=...
SMTP_PORT=587
SMTP_USERNAME=...
SMTP_PASSWORD=...
SMTP_FROM=relay@example.com
VAPID_PUBLIC_KEY=...
VAPID_PRIVATE_KEY=...
```

`task dev` and `make dev` load `.env` automatically. If you run `go run` directly, export the variables yourself.

For a minimal local start without external services, leave the secrets empty. `task dev` sets
`RELAY_DEV_MODE=true`, prints magic links to stdout and enables the dev login button.

If `config.yaml` changes the API port, the Vite proxy follows `server.port` automatically:

```yaml
server:
  host: "0.0.0.0"
  port: 8888
  base_url: "http://localhost:8888"
```

If port 8080 is already occupied, either stop the other process or use `PORT=8888 task dev`.

## 3. Boot

```bash
task setup       # install web deps, copy config if missing
task dev         # Go API + Vite
```

Open `http://localhost:5173`.

Production-style single binary:

```bash
task build
./bin/relay
```

Migrations run automatically at startup. Manual migration check:

```bash
./bin/relay migrate
```

## 4. First user / admin

Development:

- Login screen → **Development quick login** → any email (e.g. `dev@example.com`).
- The first verified user becomes Instance Admin and gets `#general` + `#announcements`.

Production:

```yaml
auth:
  allow:
    domains: ["company.pl"]
    emails: ["admin@company.pl"]
```

or env:

```bash
AUTH_ALLOW_DOMAINS=company.pl
AUTH_ALLOW_EMAILS=admin@company.pl
```

Request a magic link on the login screen. If SMTP is not ready:

```bash
./bin/relay create-admin --email admin@company.pl
```

The command prints a one-time login link; it also promotes the user to Instance Admin.

## 5. Spaces and roles

- Create a Space via command palette (`Cmd/Ctrl+K`) → **Create Space**.
- Space roles: `admin`, `member`, `readonly`. Read-only/non-members can read all Spaces
  by default but cannot post.
- Space settings: command palette → current Space → **members**, **agents**, or
  Settings → Spaces → edit (name, description, reactions).
- All Activity aggregates every readable Space.

## 6. Agents

1. Ensure `.env` has `OPENROUTER_API_KEY`; restart `task dev`.
2. Settings → Agents → **new agent**:
   - username/display name
   - model: e.g. `deepseek/deepseek-v4.1-flash` (do not prefix with `openrouter/`)
   - system prompt, optional MCP tools
3. The agent is auto-assigned to existing Spaces. Assign/disable per Space in
   Settings → Spaces → **agents** (or “enable all” on the agent).
4. Mention it in a post: `@research-agent summarise the last 20 posts`.
5. Verify:
   - an agent run appears on the post (`view run`),
   - Settings → Agents → **runs** shows status/tokens/cost/error,
   - failed runs have **retry**.
6. Default tools include read, `post.create`, `agents.invoke`, `mail.prepare`, and the
   bounded collection tools (`create`, `update`, `add`, `query`). Agents do not get
   `comment.create`; their final assistant message is the single visible reply. Per-agent defaults live in
   Settings → Agents → edit → **Relay permissions**; a Space-level allowlist can narrow
   them further. Mentions inside agent replies never trigger more agents — delegation is
   explicit via `relay.agents.invoke`; agent callers wait for the delegated run to
   finish so a reply cannot be followed by invisible background work.

### Agent presets

The create dialog has three starting points. They fill username, prompt, tools and (for
Researcher) the Exa MCP server when configured; everything remains editable.

| Preset | Use it for | Tools |
|---|---|---|
| **Writer** | briefs → publishable Markdown | read, post create, collections query, email draft |
| **Researcher** | web research with sources | Writer tools + `exa_search` MCP |
| **Operator** | collections, schemas, cost stats | Writer tools + collection create/update/add + email draft |

The model field is left blank so the instance default applies. Examples:

```text
@writer napisz artykuł o modelu SaaS na podstawie $brief.md
@researcher sprawdź, jakie są ceny podobnych narzędzi w 2026
@operator utwórz kolekcję contacts i dodaj Annę
@operator ile kosztowały runy deepseek w tym tygodniu?
```

If Exa is not configured (`agents.mcp_servers` in `config.yaml`), Researcher still works
from Relay context but has no web search; the preset shows a warning.

### Outbound MCP tools

Configure instance servers in `config.yaml` (see the Exa example), restart, then select
them in the agent editor. Tool names are `mcp__<server>__<tool>`. A broken MCP server is
logged in the run and does not disable native tools.

### Inbound MCP

Create a token in Settings → API tokens with the scopes you need
(`posts:read/write`, `comments:read/write`, `spaces:read`, `agents:invoke`, …).
Point an MCP client at:

```text
POST https://relay.example.com/mcp
Authorization: Bearer <token>
```

The server is streamable HTTP JSON-RPC (`initialize`, `tools/list`, `tools/call`,
`ping`). Agents runtime does not use MCP internally; MCP is for external clients.

## 7. Collections

1. Open command palette → **Collections** in a Space.
2. Create a collection with a JSON Schema in the UI, or ask an agent that has
   `relay.collections.create`. Example schema `contacts`:

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["name", "email"],
  "properties": {
    "name": { "type": "string" },
    "email": { "type": "string", "format": "email" },
    "company": { "type": "string" },
    "status": { "type": "string", "enum": ["lead", "active", "closed"] },
    "amount": { "type": "number" },
    "date": { "type": "string", "format": "date" }
  }
}
```

3. Add items manually or ask an agent:

```text
@research-agent dodaj do kolekcji contacts: Anna Kowalska, anna@example.com, Acme, lead
```

4. Query:

```text
@research-agent ile kontaktów mieliśmy w 2026?
```

The agent calls `relay.collections.query` with `count`/`sum` and filter. Inspect the
collection table in UI for the same data.

Every Space with agents also gets `llm_costs` automatically. Each completed, failed or
cancelled run appends model/provider, tokens, cost, iterations, tool-call count, duration
and the triggering post/comment id. Ask things like:

```text
@research-agent ile kosztowały runy w tym tygodniu?
@research-agent pokaż sumę kosztów per model w listopadzie
@research-agent ile runów failed było w general?
```

Reference a collection from a post or prompt with `%`:

```text
@research-agent podsumuj %contacts i powiedz, ile wydaliśmy w 2026
```

The agent receives the schema and item count, not the rows, and calls
`relay.collections.query` for data. `%` autocompletes in the composer.

An agent can also create or evolve the schema itself:

```text
@research-agent utwórz kolekcję contacts ze schematem: name, email, company, status, amount
@research-agent dodaj pole source_url do schematu contacts
```

`schema` is validated server-side (JSON Schema 2020-12, `type: object`); a change creates a
new schema version and does not rewrite existing items. If an agent has an explicit
allowlist that predates these tools, tick `relay.collections.create` /
`relay.collections.update` in Settings → Agents → edit → **Relay permissions**.

## 8. Artifacts

1. Command palette → **Artifacts** → create `content-creator.md`.
2. Reference it explicitly in a post:

```text
@deepseek zrób research i artykuł wg $content-creator.md
```

Only that artifact is injected into the agent context (capped). There is no skill
catalog and no automatic artifact injection. Artifacts can also be linked from other
artifacts and have attachments, revisions, and backlinks.

## 9. Posts: pin, archive, move, watch, secrets

- Post menu → **Pin to Space** / **Unpin** (Space admins).
- Post menu → **Archive post** / restore. Toolbar toggle **archived** shows archived posts.
- Post menu → **Move to Space…** (author, source/target admin, instance admin). Posts with
  encrypted secrets cannot move.
- Thread → **watch** enables push/email notifications for replies.
- Post/thread composer → lock icon / **Add encrypted secret**: OpenPGP-encrypted to the
  Space's active Vault keys; reveal requires an unlocked Vault key.
- Interactive tasks: `- [ ] item` toggles in posts; `$`/`@`/`#` autocomplete in the
  composer.

## 10. Email

`mail.enabled` controls **inbound** polling. Outbound (notifications and `/mail`) is
controlled by `mail.outbound.enabled` + `manual_send`, so manual email can work with
inbound disabled. Enable both for the full two-way interface:

```yaml
mail:
  enabled: true
  address: "inbox@example.com"      # inbound plus address
  contact: "inbox@example.com"      # Reply-To for outbound
  default_space: general
  policy: quarantine                # open | domain | allowlist | quarantine
  allowed_domains: []
  inbound:
    driver: imap                    # imap | pop3
    host: "${IMAP_HOST}"
    port: 993
    username: "${IMAP_USERNAME}"
    password: "${IMAP_PASSWORD}"
    mailbox: INBOX
    tls: true
    poll_seconds: 60
  outbound:
    enabled: true
    from: "relay@example.com"
    manual_send: true
  require_dkim: false
```

`SMTP_HOST`/`SMTP_PASSWORD` etc. are the same SMTP used for magic links.

### Verify inbound

```bash
go run ./cmd/relay mail test       # connection test
go run ./cmd/relay mail poll-once  # one poll; prints processed/quarantined counts
```

Send a message to `inbox+general@example.com` (or `inbox@` for the default Space) from a
verified user email. It should create a post. Unknown senders/Spaces are quarantined;
admins see them in Settings → Email.

### Reply by email

- Outbound notifications set `Reply-To: inbox+general@example.com`, `Message-ID`, and
  `References`.
- Reply from the mailbox; the inbound poller routes it to the same post/thread.
- A reply to a comment targets its top-level thread parent.

### Manual `/mail`

In the composer type `/mail` → form with **To**, **Cc**, **Bcc**, **Subject**, **Body**.
It queues SMTP and creates an email card post in the current Space:

- `From`: Relay's configured sender
- `Reply-To`: `contact+<space>@domain`
- card shows subject, To/Cc, dynamic Status (queued/sent/failed) and the body; Bcc is hidden
- requires a Space writer and `manual_send: true`

### Email limitations

- IMAP `tls: true` means implicit TLS (993); STARTTLS-only providers need a code change.
- `require_dkim` trusts `Authentication-Results`; it is not cryptographic DKIM validation.
- Email-only guests cannot self-upgrade; an admin must clear the guest flag (not exposed
  yet).
- Outbox is at-least-once; crashes can resend. No bounce processing yet.
- Mail policy is instance-wide, not per-Space.

## 11. Theme

`Cmd/Ctrl+K` → **Appearance** → Theme: **System** (default), **Light** or **Dark**. The
preference is stored in `localStorage` and System follows the OS; Mermaid diagrams and
meta theme-color update with it.

## 12. PWA / notifications

- Install via browser menu or the palette **Install Relay**.
- Offline: cached timeline snapshot, local drafts, queued posts; reconnect flushes the
  outbox with idempotency keys.
- Push: Settings → Notifications → enable; allow browser permission. iOS requires
  “Add to Home Screen” first.
- VAPID keys are required for real push; leave empty to disable.

## 13. Test checklist

Automated:

```bash
task test                 # Go race tests + frontend typecheck/tests
task test:go
task test:web
task build
task doctor
```

Manual smoke:

1. Login (dev or magic link); create a Space; post with Markdown, code, Mermaid, task list.
2. Upload an image; attach a file to an existing post; remove it.
3. Mention a human and an agent; reply directly to the agent's comment without typing
   `@` and verify it runs; check `@`/`$`/`%` autocomplete in the reply box.
4. Pin, archive, move a post; verify filters/threads.
5. Create a collection/schema; add/query with an agent.
6. Create an artifact; reference `$artifact.md` from a post; verify agent context.
7. Create a post secret; reveal with an unlocked Vault key; verify ciphertext only on
   the wire.
8. Email: inbound post, reply, quarantine, outbound notification, `/mail` card.
9. Install PWA; go offline; draft/queue; reconnect.
10. MCP: `initialize` and `tools/list` with a scoped bearer token.

## 14. Fly.io deployment

See [`11-deployment.md`](11-deployment.md) for the full walkthrough. Minimal:

```bash
fly launch --no-deploy
fly volumes create relay_data --region waw --size 1
fly secrets set \
  AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=... \
  AWS_ENDPOINT_URL_S3=https://fly.storage.tigris.dev AWS_REGION=auto \
  BUCKET_NAME=relay-uploads \
  LITESTREAM_BUCKET=relay-backups \
  LITESTREAM_ACCESS_KEY_ID=... LITESTREAM_SECRET_ACCESS_KEY=... \
  AUTH_ALLOW_DOMAINS=company.pl \
  SMTP_HOST=... SMTP_PASSWORD=... SMTP_FROM=relay@example.com \
  OPENROUTER_API_KEY=... \
  IMAP_HOST=... IMAP_USERNAME=... IMAP_PASSWORD=... \
  VAPID_PUBLIC_KEY=... VAPID_PRIVATE_KEY=...
fly deploy
```

Keep one machine. 256 MB is the baseline; use 512 MB for heavier agent use.
Test `/healthz`, `/readyz`, a real magic link, uploads, a restore to a temp database, and
an IMAP poll. Litestream restore must be verified independently before trusting it.

## 15. Troubleshooting

| Symptom | Check |
|---|---|
| Login POST hits a Python/static server | Vite proxy follows `config.yaml`/`PORT`; restart `task dev`; port 8080 may be occupied |
| Agents fail immediately | `task doctor` → OpenRouter; `.env` loaded? agent model valid? run details |
| Agent refuses to post | tool allowlist / Space assignment; Settings → Agents → runs |
| MCP tools missing | `mcp_servers` config, agent selection, server URL/headers, run events |
| Collections 403 | Space membership/role; agent tool allowlist (`collections.create/update`); schema must be `type: object` |
| Email not polling | `mail.enabled`, IMAP creds, `mail test`; quarantine has reason |
| Magic link missing | SMTP secrets, `task doctor`, spam, allowlist |
| Uploads fail | MIME/size allowlist, local storage permissions, Tigris credentials |
| Restore looks empty | replica path/generation, `litestream generations`, restore log |
