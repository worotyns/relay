# Agent runtime

Agents are first-class Relay users with `user_type='agent'`, a linked `agents` row and
the same mention/comment mechanics as humans. The harness is small and custom; no
external agent framework.

## Trigger flow

```
post/comment created
  └─ mentions resolved (@username → users)
       └─ transaction:
            insert post/comment
            insert mentions
            insert agent_runs (queued)
            insert jobs (type=agent.run, payload={run_id})
            insert events
  └─ after commit: dispatcher wakes workers, emits agent.started
```

Post creation and job creation are in one SQLite transaction. A crash after commit is
recovered because the job is durable.

## Worker loop

- `workers.agent_concurrency` (default 2) goroutines.
- Claim: `UPDATE jobs SET status='running', locked_until=?, locked_by=? WHERE id IN
  (SELECT id FROM jobs WHERE status='queued' AND available_at<=? ORDER BY created_at
  LIMIT 1) AND status='queued' RETURNING *`.
- Lease 2 minutes, heartbeat extends it; expired leases are reclaimed after restart.
- Retry with exponential backoff + jitter (1 s, 2 s, 4 s … capped 5 min), max 3 attempts,
  then `dead`.
- Idempotency: a run only publishes once (`agent_runs.status` transition guards it) and
  carries a deterministic idempotency key for the created comment.
- Cancellation: status `cancelled` is checked between model turns and before tool calls.

## Run limits

- `max_iterations` (default 8) — model/tool round trips.
- `max_runtime_seconds` (default 120).
- `max_input_tokens` / `max_output_tokens` per run (default 24k / 4k).
- `max_cost_usd` per run (default 0.25) and `max_cost_usd_per_day` per agent
  (default 10.00).
- Triggering: an agent runs when a **human** @mentions it, or when a human replies
  directly to its comment (or to its post for a top-level reply) without an explicit
  mention. An explicit `@agent` wins, so replying under agent A while addressing agent
  B only wakes B. Agent-authored and email-guest messages never trigger runs.
- `max_agent_depth` (default 2) — explicit `relay.agents.invoke` chains. A run inherits
  `depth = parent.depth + 1`; at the limit, further invokes are rejected. Mentions inside
  agent-authored posts/comments are informational only and never enqueue runs, so one
  human mention cannot fan out to every agent in the Space.
- Per-agent concurrency 1 by default (no self-overlap in the same Space).

## Context builder

Only data the agent is allowed to see:

1. Triggering post and comment (full text, up to 10 000 chars each).
2. The triggering thread as a bounded excerpt: up to 20 comments, 1 000 chars each,
   oldest first. The system prompt tells the agent to use `relay.comments.list` with
   `limit`/`offset` when it needs the full conversation.
3. Space description and the last N posts (default 20) from assigned Spaces.
4. Mentioning user and participant display names.
5. Agent system prompt and tool definitions.

Vault content, private keys, other Spaces' Vault metadata and API tokens are never
included. External content (post bodies, attachments' text) is untrusted input; it is
delimited and the system prompt says so.

## Model gateway

OpenRouter via its OpenAI-compatible `POST /api/v1/chat/completions`:

```json
{
  "model": "anthropic/claude-sonnet-4",
  "messages": [...],
  "tools": [{"type":"function","function":{"name":"relay.post.get","parameters":{...}}}],
  "tool_choice": "auto",
  "max_tokens": 4096,
  "usage": {"include": true}
}
```

- Timeout per request: 60 s; total run budget enforced independently.
- Retries only on 429/5xx with jitter; never retry a completed tool side effect.
- Usage is recorded when present (`prompt_tokens`, `completion_tokens`, cost from the
  response or a static price table fallback).
- Provider errors are stored as a sanitized code/message, not raw payloads.

## Tools

Native, schema-validated, permission-checked:

```
relay.timeline.list    { space_slug?, tag?, limit?, cursor? }
relay.post.get         { post_id, include_comments? }
relay.post.create      { space_slug, content, tag_slugs? }
relay.comment.create   (human/MCP only; agents publish from their final message)
relay.comments.list    { post_id, limit?, offset? }
relay.spaces.list      {}
relay.spaces.get       { slug }
relay.mentions.list    { limit?, unread_only? }
relay.agents.list      {}
relay.agents.invoke    { space_slug, agent, prompt, post_id? }   # agent caller waits for the result
relay.artifacts.list   { space_slug? }
relay.artifacts.get    { id? | space_slug+slug }
relay.collections.list   { space_slug? }
relay.collections.get    { space_slug, collection }
relay.collections.create { space_slug, slug, name, description?, schema }
relay.collections.update { space_slug, collection, name?, description?, schema? }
relay.collections.add    { space_slug, collection, item, post_id? }
relay.collections.query  { space_slug, collection, filter?, sort?, limit?, aggregate? }
relay.mail.prepare       { space_slug, to, cc?, bcc?, subject, body, post_id?, parent_id? }
```

Rules for every tool:

- JSON Schema validation before execution; unknown fields rejected.
- Permission check against the agent's Space assignment and tool allowlist.
- Space visibility and write checks identical to REST.
- Structured result `{ ok: true, data }` or `{ ok: false, error: { code, message } }`;
  errors are shown to the model but never leak secrets.
- Execution metadata (`run_id`, tool, duration, ok) goes to `agent_run_events`.
- `mail.prepare` only creates a draft for human approval; there is no agent `mail.send`.
- No shell, filesystem, network or Vault tools exist.

Publishing: when the model produces a final assistant message, the runtime creates a
comment on the trigger post (default) or a post in the Space if the run was invoked
without a trigger. The agent's username is the author, and the result is broadcast via
The top-level agent publishes exactly one reply (its final assistant message). Runs
invoked by another agent (`depth > 0` or `parent_run_id` set) are internal: their output
is stored as an `output` run event and is **not** posted into the human thread. SSE
`post.created`/`comment.created` fire only for the top-level reply.

## Statuses

`queued → running → (waiting_for_tool) → completed | failed | cancelled`

Each transition writes `agent_run_events` and an SSE event at start/end. A failed run
posts nothing by default; every terminal run is also appended to the Space's
`llm_costs` collection (model, tokens, cost, iterations, tool calls), and the run chip
shows `failed` plus the sanitized reason
(provider status and message, e.g. `HTTP 401 …`), and the run dialog lists the error and
tool events. No raw request or response payload is stored.

## Agent management API

- Create/update agent: Instance Admin only. Validates username uniqueness, provider,
  model string, limits.
- Assign to Space: Space Admin. Per-Space tool allowlist.
- Invoke manually: member with write access, rate limited.
- Run history: last 50 runs with tokens, cost, duration, status, tool count.

## Outbound MCP servers (agent tools)

Agents can use external MCP servers as tools. The instance operator configures the
servers; an Instance Admin selects which ones each agent may use:

```yaml
agents:
  mcp_servers:
    - id: search
      name: Search
      url: "https://search-mcp.example.com/mcp"
      headers:
        Authorization: "Bearer ${SEARCH_MCP_TOKEN}"
      timeout_seconds: 30
```

- Only Streamable HTTP MCP servers are supported (no stdio/subprocess servers), so the
  Relay process never spawns commands.
- Tool names are namespaced: `mcp__<server_id>__<tool>`; the model sees the remote
  description and JSON input schema.
- `initialize` + `tools/list` run at the start of an agent run; failures are recorded in
  `agent_run_events` and do not disable native `relay.*` tools.
- `tools/call` is timeout-bounded and its result is fed back to the model. Results are
  capped; errors are shown to the model as structured tool failures.
- Selecting a server is per agent (`agents.mcp_servers`); no user can inject an arbitrary
  URL at run time. Server headers/secrets stay server-side.
- MCP tools are never Vault tools. A configured search/research server can expose search
  without Relay implementing search itself.

The API exposes configured server ids/names at `GET /api/v1/mcp-servers` (Instance Admin)
and agents accept `mcp_servers: ["search"]` on create/update.

## MCP server (inbound)

`POST /mcp`, bearer auth, MCP Streamable HTTP. This is for external clients/harnesses;
the built-in agent runtime uses native tools and optional outbound MCP servers instead:

- `initialize` → protocol version, capabilities `{ tools: {} }`, server info.
- `tools/list` → the same tool schemas, filtered by the token's scopes/permissions.
- `tools/call` → same validation and permission path as the internal runtime.
- `ping` → `{}`.
- Errors use JSON-RPC error codes; auth failures return HTTP 401.

MCP tokens need `agents:invoke` (or a dedicated `mcp` scope) and never gain Vault
access.

## Observability

- Per-run: model, tokens, cost, duration, iteration count, tool calls, error code.
- Admin diagnostics: queue depth, oldest queued job, running runs, failure rate.
- Logs: `run_id`, `agent_id`, `space_id`, `tool`; never prompts containing secrets
  beyond what the user posted (Vault is out of scope entirely).
