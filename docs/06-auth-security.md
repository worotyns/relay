# Authentication, authorization and security

## Magic links

1. `POST /auth/request-link { email }`
   - Normalize email (trim, lowercase).
   - Always answer `202` after the same amount of work to prevent enumeration.
   - Check allowlists; if not allowed, still return `202` but do not create a token.
   - Generate 32 random bytes → base64url token. Store `sha256(token)` with 15 min
     expiry, request IP and a coarse user agent.
   - Send `${base_url}/auth/verify?token=…` via SMTP.
   - Rate limit: 5 requests / 15 min per IP and per email.
2. `POST /auth/verify { token }`
   - Hash, look up, require unused and unexpired; mark used in the same transaction.
   - Find user by email or create one. The **first** user becomes Instance Admin.
   - Create a session: 32 random bytes, store `sha256`, 30-day expiry.
   - Set `relay_session` (HttpOnly, Secure in production, SameSite=Lax, Path=/) and
     `relay_csrf` (readable, SameSite=Lax, random 32 bytes).
3. `POST /auth/logout` deletes the session row and clears cookies.

Allowlists:

```yaml
auth:
  allow:
    domains: ["company.pl"]
    emails: ["admin@company.pl"]
```

An empty allowlist denies everyone except when `RELAY_DEV_MODE=true`, where any email
is accepted and the magic link is printed to the log. Production refuses to start with
`allow` empty unless `auth.allow_all: true` is explicitly set. The same values can be
set with `AUTH_ALLOW_DOMAINS` (comma-separated), `AUTH_ALLOW_EMAILS` (comma-separated)
and `AUTH_ALLOW_ALL=true`.

## Sessions

- Token hashed at rest (SHA-256). Only the raw cookie value identifies the session.
- Expiry checked on every request; `last_seen_at` updated at most once per 5 minutes.
- Passwordless only. No passwords are stored.

## CSRF

- `SameSite=Lax` cookies.
- Mutating requests (`POST`, `PATCH`, `PUT`, `DELETE`) authenticated by cookie require
  header `X-CSRF-Token` equal to the `relay_csrf` cookie value.
- `Origin`/`Referer`, when present, must match `server.base_url`.
- Bearer-token requests are exempt and must not carry session cookies for authorization.

## Sessions vs API tokens

Bearer tokens are hashed at rest, displayed once, and carry scopes:

```
posts:read posts:write comments:read comments:write spaces:read
agents:invoke vault:metadata media:write
```

There is deliberately no `vault:decrypt` scope. Instance Admin owns agent creation and
diagnostics. A token's effective permissions are the intersection of its scopes and the
owning user's permissions.

## Roles

| Role | Read | Write posts/comments | Manage Space | Manage members | Vault |
|---|---|---|---|---|---|
| Instance Admin | all | all | all | all | member Spaces + metadata |
| Space Admin | yes | yes | yes | yes | yes |
| Member | yes | yes | no | no | yes |
| Read-only | yes | no | no | no | no |
| Non-member authenticated | yes | no | no | no | no |
| Agent | via assigned Spaces | via assigned Spaces + perms | no | no | **never** |

- All authenticated users discover and read all Spaces (shared visibility).
- Write access requires an explicit `space_members` row with `admin` or `member`.
- Archived Spaces are read-only for everyone except Instance Admin.
- Space Admins cannot elevate to Instance Admin or manage API tokens of others.
- Agents are users (`user_type='agent'`) but can never authenticate interactively,
  never receive magic links, and never access Vault.

## Agent permissions

Per Space, `space_agents.tool_permissions_json` may restrict tools:

```json
{"allow": ["relay.timeline.list", "relay.post.get", "relay.comment.create"]}
```

Default when absent: all read tools + `relay.comment.create` in Spaces where the agent
is enabled. Write tools additionally require the agent to be assigned to the Space.
Every tool call re-checks the permission at execution time; prompts are not trusted.

## Security headers

```
Content-Security-Policy:
  default-src 'self';
  script-src 'self';
  style-src 'self' 'unsafe-inline';
  img-src 'self' data: blob:;
  connect-src 'self';
  font-src 'self';
  object-src 'none';
  base-uri 'self';
  frame-ancestors 'none';
  form-action 'self';
Strict-Transport-Security: max-age=31536000; includeSubDomains
X-Content-Type-Options: nosniff
Referrer-Policy: strict-origin-when-cross-origin
Permissions-Policy: camera=(), microphone=(), geolocation=()
Cross-Origin-Opener-Policy: same-origin
```

Vault needs no `wasm-unsafe-eval`; OpenPGP.js is bundled as JS. If a dependency needs
WebAssembly, add `'wasm-unsafe-eval'` only for the Vault chunk and document why.

## Input handling

- JSON bodies capped at 1 MB (media multipart 8 MB).
- Markdown stored as text and rendered with raw HTML disabled.
- Usernames and Space slugs validated against strict regexes.
- All SQL uses prepared statements.
- Uploads: extension and magic-byte checks against the MIME allowlist; randomized
  storage keys; `Content-Disposition` with sanitized filenames.
- No user-controlled paths touch the filesystem.
- Logs redact `Authorization`, cookies, tokens, SMTP passwords, OpenRouter keys and
  Vault payloads.

## Rate limiting

In-memory token buckets (single instance):

- Auth: 5 / 15 min per IP and per email.
- Post/comment create: 30 / min per user.
- Media upload: 20 / min per user.
- API general: 300 / min per token/user.
- Agent invoke: 5 / min per user, plus per-agent concurrency.

429 responses carry `Retry-After`. Limits are configurable.

## Vault threat model

Documented in [08-vault.md](08-vault.md). Summary: the server never sees plaintext or
private keys; an XSS or a malicious server serving modified JS can still capture an
unlocked key. Mitigations: strict CSP, dependency audit, signed releases, reproducible
client build instructions, and auto-lock.
