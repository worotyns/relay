# Email integration (IMAP/POP3 + SMTP)

Goal: make Relay reachable from a normal mailbox and make replies work in both
directions, without turning email into an unauthenticated write API.

## Recommended shape

- **IMAP first**, with a POP3 adapter for simple hosts. IMAP gives UIDs, folders and
  reliable "already processed" state; POP3 is legacy and loses state on delete.
- One inbound mailbox per instance (config), optionally per-Space aliases via plus
  addressing. Multi-account is a later extension.
- Inbound processing is a durable worker, not an HTTP handler. Raw mail is deduplicated
  by `Message-ID`; failures go to a quarantine table, never silently disappear.
- Outbound notifications and `/mail` messages use proper `Message-ID` /
  `In-Reply-To` / `References` headers, and their IDs are stored in `mail_threads`, so a
  normal email reply lands in the right thread. Migration `0015` backfills mappings for
  older outbox rows.
- **Email-only guests are first-class.** A public `contact@domain` inbox can create a
  lightweight guest identity from the sender address and route the message into a Space.
  Guests never log in to Relay, never get API/Vault/agent access, and only participate by
  email. Interactive guest accounts (with a UI) are not needed.
- Unknown senders can be quarantined instead, depending on the Space policy.

## Address routing

Configured address: `inbox@domain.pl`.

| Recipient | Result |
|---|---|
| `inbox@domain.pl` | default Space (config) |
| `inbox+general@domain.pl` | new post in `#general` |
| `inbox+client-acme@domain.pl` | new post in that Space (must exist) |
| unknown `+space` | reject + admin notification; do not silently post to general |

Subject / headers:

- `[id:<post-id>]` or `[relay:<post-id>]` in the subject → comment on that post.
- `In-Reply-To` / last `References` matching an outbound message → reply to that thread.
  This is preferred over subject tokens.
- Otherwise → new post in the plus-addressed Space. The subject becomes a Markdown
  heading in the post body; `#tag` in the subject becomes post tags.

The plus suffix is validated against `spaces.slug` and the sender's write access.

## Identity and permissions

- Sender `From:` must match a **verified** user email in `users.email`.
- The user must be able to write in the target Space (admin/member). Otherwise the
  message is quarantined with reason `not_a_member` / `unknown_sender`.
- Optional `Authentication-Results`/DKIM check (`mail.require_dkim`) for stricter hosts.
  Do not treat SPF/DKIM alone as identity; the From allowlist is authoritative.
- Optional signed reply token in the address later (`inbox+general.<token>@`) for
  anti-spoofing; v1 uses From + DKIM + quarantine.

## Inbound pipeline

1. IMAP poller reads UID > stored `last_uid` (per `uidvalidity`), or POP3 `UIDL`.
2. Parse MIME with `go-message`: prefer `text/plain`, fallback sanitized HTML→text.
3. Strip quoted reply and signature for comments; keep raw size metadata, not raw body
   in logs.
4. Deduplicate by `Message-ID` in `mail_messages`.
5. Resolve thread: `In-Reply-To`/`References` → `mail_threads`, then `[id:…]` subject,
   then `+space` new post.
6. Validate sender, Space write access, attachment limits/MIME.
7. In one transaction: create post/comment, mentions, attachments, mark mail processed.
8. Emit normal SSE events; agent mentions from email work like any other post.
9. On error: quarantine + admin-visible reason; do not mark as processed until fixed.

## Outbound replies and notifications

- On mention/reply/watch (per user preferences), enqueue `mail_outbox`:
  - `To` the user, `Reply-To: inbox+<space>@domain`,
    `Message-ID: <relay.<post-id>.<comment-id>@domain>`,
    `In-Reply-To`/`References` pointing at the guest message being answered, with the
    full ancestor chain stored in `mail_threads.references_json`,
    `Auto-Submitted: auto-generated`.
  - Subject is just `Re: <post title>`; Relay IDs live in `X-Relay-Post-Id` /
    `X-Relay-Comment-Id` headers, never in the subject.
  - multipart text + simple escaped HTML; the body is the user content only. Guest
    usernames (`@mail-…`) are stripped, and there is no signature, footer or “open in
    Relay” link.
- When replying in the stream to an email guest, the reply box shows an
  “This reply will also be emailed to …” banner and an optional To/Subject/Body preview.
- SMTP worker retries with backoff; durable rows survive restarts.
- Suppress loops: ignore `Auto-Submitted`, `Precedence: bulk`, `X-Autoreply`, and mail
  whose From is the Relay address. Do not email the author of the triggering message.
- Bounces: mark the outbox failed; optionally disable a user's email notifications after
  repeated hard bounces (later).

## Agent-prepared drafts (`relay.mail.prepare`)

Agents can prepare an email but cannot send it:

- `relay.mail.prepare { space_slug, to, cc?, bcc?, subject, body, post_id?, parent_id? }`
  creates a normal post/comment plus an email card with status **draft**. Nothing is
  queued to SMTP.
- The card shows **Approve & send** and **Discard** to Space writers/admins. Approve
  creates the outbox rows (Bcc included, still hidden from the Space); Discard removes
  the draft card and soft-deletes its stream item.
- Bcc addresses are stored server-side in `mail_cards.bcc_json`; only `bcc_count` is in
  the card API.
- There is deliberately no `relay.mail.send` tool. Agents must never claim an email was
  sent — only that a draft is ready for approval.

## Manual send (`/mail`)

A user can send an email from Relay without leaving the stream.

- `/mail` in the composer (or the command palette) opens a compact modal:
  `To`, `Cc`, `Bcc`, `Subject`, `Body`. Attachments are a later extension.
- Sending from a post/thread attaches the email to that thread; a standalone send
  creates a post in the current Space.
- The resulting stream item is an **email card** (not raw Markdown): subject, `To`, `Cc`,
  dynamic `Status` (queued/sent/failed), and a collapsible body. The status is refreshed by
  the outbox worker; Bcc is shown only as a hidden count. The body is visible to the Space
  like any post; this is not a private mail client.
- `From` is Relay's configured sender (display name + `relay@domain`), `Reply-To` is the
  sending user's verified email. Outbound `Message-ID`/`References` are stored so replies
  route back to the same post/thread. The sender must be a Space writer.
- `POST /api/v1/mail/send` `{ space_slug, post_id?, to, cc?, bcc?, subject, body }`
  creates the card and a durable `mail_outbox` row. Rate-limit per user and validate
  recipients; manual send can be disabled or restricted in config.
- Config: `mail.outbound.manual_send: true|false` (default false), optional recipient
  allowlist/domain policy, body size limit.
- This is intentionally a small form, not an email client: no inbox UI, no arbitrary
  HTML, no permanent copies of external mail beyond the stream card and thread mapping.

## Data model

```
mail_accounts      id, kind (imap|pop3), host, port, username, mailbox,
                   last_uidvalidity, last_uid, last_poll_at, last_error
mail_messages      id, message_id unique, account_id, uid, from_email, subject,
                   space_id, post_id, comment_id, status, reason, received_at, processed_at
mail_threads       message_id, post_id, comment_id, created_at
mail_outbox        id, user_id, to_email, subject, body_text, body_html, headers_json,
                   status, attempts, available_at, last_error, created_at
mail_quarantine    id, message_id, from_email, subject, reason, raw_ref, created_at
```

Credentials come from config/env, never from the database. `mail_messages` keeps no raw
body by default; quarantine may keep a bounded raw copy for admin review.

## Config sketch

`mail.enabled` gates inbound polling. Outbound and manual send are gated separately by
`mail.outbound.enabled` / `manual_send`; a Relay instance can send without IMAP/POP3.

```yaml
mail:
  enabled: true
  address: "inbox@domain.pl"
  default_space: general
  inbound:
    driver: imap            # imap | pop3
    host: "${IMAP_HOST}"
    port: 993
    username: "${IMAP_USERNAME}"
    password: "${IMAP_PASSWORD}"
    mailbox: INBOX
    tls: true
    poll_seconds: 60
  outbound:
    enabled: true
    from: "relay@domain.pl"
  require_dkim: false
  max_message_bytes: 10485760
```

## UI / operations

- Settings → Email (Instance Admin): connection test, address patterns, last poll,
  quarantine list with actions (retry, discard, link user), toggle outbound mail.
- Per-user: email notifications on/off, mention/reply/watch preferences.
- Per-Space: inbound enabled, default tags? (later), guest policy (later).
- Diagnostics: IMAP/SMTP status, last UID, queue length, last error; no secrets.
- CLI: `relay mail test`, `relay mail poll-once`, `relay mail quarantine`.

## POP3 notes

POP3 has no folders or stable UID beyond `UIDL`. Poll with `UIDL`, avoid `DELE` until the
message is processed, and keep a local seen set. Do not use POP3 for shared mailboxes.

## Email-only guests (public contact inbox)

The primary use case is not “a guest logs into Relay”. It is:

```
someone → contact@domain.pl (or contact+client-acme@domain.pl)
        → post/comment in the Space
        → Relay users reply in the stream
        → the guest receives email and replies by email
        → reply lands back in the same thread
```

There is no Relay UI, session, API token, Vault or agent access for an email guest.

### Guest identity

- Add `users.user_type = 'guest'` (or a `mail_contacts` row linked to a guest user).
- On first accepted message, create/reuse a guest user keyed by normalized email:
  - username: `mail-<short-hash>` (or a readable slug), display name from `From:`;
  - `user_type='guest'`, `status='active'`, never able to authenticate;
  - email is visible to Instance Admin/Space admins, not rendered publicly to other
    users (show display name + `email guest`).
- If the same email later registers normally, link/upgrade the guest user and keep
  authorship.
- Guests can only write via the mail worker for the Space(s) allowed by policy; the
  REST/MCP permission layer rejects guest tokens/sessions.

### Guest policy

Per Space or instance:

```yaml
mail:
  contact:
    address: "contact@domain.pl"
    default_space: inbox
    policy: allowlist       # open | domain | allowlist | quarantine
    allowed_domains: []
```

- `open` — any sender becomes an email guest in the default Space (spam controls still
  apply);
- `domain` — only listed domains;
- `allowlist` — known senders;
- `quarantine` — admin reviews before it becomes a guest/post.

Default to `allowlist` or `quarantine`; open contact is an explicit choice. Rate-limit
per sender/domain, cap message size, and require DKIM/SPF signals for `open`.

### Replying to a guest

- Relay user replies in the stream → normal outbound notification to the guest with
  `Reply-To: contact+<space>@domain` and thread headers.
- Guest replies → resolved by `In-Reply-To`/`References`/`[id:…]`, attributed to the
  guest user, and appears as a normal comment.
- Guests never receive other Spaces, mentions outside their thread, or Vault content.
- Deleting a post/comment cancels queued email notifications and pending agent runs for
  it. Mail already handed to SMTP cannot be recalled.
- Email guests cannot trigger agents, even with an explicit `@agent`; agents are only
  woken by authenticated human replies/mentions.
- If a guest is later invited/registers, the email history stays attached to the user.

## Testing

- IMAP/POP3 parser fixtures (plus address, subject token, References, HTML-only, quoted
  reply, attachment, auto-reply).
- Sender allowlist/membership/quarantine.
- Idempotency by Message-ID; restart mid-poll.
- Reply threading through outbound Message-ID.
- SMTP outbox retry and loop suppression.
- End-to-end: send mail → post → notification → reply → comment.
