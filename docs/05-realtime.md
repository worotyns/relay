# Realtime (SSE)

Endpoint: `GET /api/v1/events/stream`

- Auth: session cookie or bearer token. Unauthenticated → 401.
- Response: `text/event-stream`, `Cache-Control: no-cache, no-transform`,
  `Connection: keep-alive`, `X-Accel-Buffering: no`.
- Heartbeat comment every 20 s to defeat idle proxies.
- `id:` is the `events.id` (autoincrement). On reconnect the browser sends
  `Last-Event-ID`; the hub replays up to 200 persisted events after that ID that the
  user may read, then continues live.
- A slow consumer is disconnected after 1000 queued events rather than buffering
  without bound.

## Event envelope

```
id: 9021
event: post.created
data: {"event_id":9021,"type":"post.created","space_id":"…","actor_id":"…","payload":{…},"created_at":"…"}
```

## Event types

| Type | Payload | Notes |
|---|---|---|
| `post.created` | full post object (compact) | includes `space.slug` |
| `post.updated` | post object | |
| `post.deleted` | `{post_id}` | tombstone |
| `comment.created` | comment + `post_id` | |
| `comment.updated` | comment | |
| `comment.deleted` | `{comment_id, post_id}` | |
| `reaction.updated` | `{post_id?, comment_id?, emoji, count}` | |
| `mention.created` | `{mention_id, post_id?, comment_id?, username}` | recipient-targeted |
| `agent.started` | `{run_id, agent_id, post_id}` | |
| `agent.completed` | `{run_id, agent_id, status, cost_usd}` | |
| `agent.failed` | `{run_id, agent_id, error_code}` | no raw provider payload |
| `vault.updated` | `{note_id, revision}` | **never ciphertext, never titles** |
| `mail.updated` | `{card_id, status, post_id?, comment_id?}` | outbox status change |
| `space.updated` | space object | |

## Authorization

- All authenticated users can read all Spaces, so timeline events fan out to every
  connected session except the actor's own tab (client dedupes by ID instead).
- `mention.created` is sent only to the mentioned user's sessions.
- `vault.updated` is sent only to users who are members of the Space (admins/members),
  and carries no content. Even though Spaces are readable by all, Vault is scoped to
  members; non-members do not receive the event.
- Event payloads are built from the same serializers as the REST API, so permissions
  and redaction are consistent.

## Delivery semantics

- At-least-once from the client's perspective; clients dedupe by `event_id` or entity ID.
- Events are inserted in the same transaction as the domain change where practical;
  the in-process dispatcher publishes after commit.
- SSE is an enhancement: clients refetch on reconnect and on `visibilitychange`.
- Vault content never enters the event log or SSE stream.

## Client behavior

`web/src/lib/sse.ts`:

1. Connect with `withCredentials`.
2. Track `lastEventId`; pass `Last-Event-ID` on reconnect (native EventSource does
   this automatically when `id:` is set).
3. Exponential backoff 1 s → 30 s with jitter.
4. On `open`, invalidate TanStack Query caches for timeline and the open thread.
5. Pause when `document.hidden`, resume with a refetch on visibility.
