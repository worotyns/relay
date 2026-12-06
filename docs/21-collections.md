# Collections

Collections are small, schema-backed datasets owned by a Space. A JSON Schema defines the
item contract; people and agents add items that validate against it; agents query/count/sum
them through tools instead of scraping prose.

The schema can be created or evolved by a Space admin in the UI, by an API client with
`collections:write`, or by an assigned agent through `relay.collections.create` /
`relay.collections.update` (when those tools are in its allowlist).

This is deliberately a **small structured store**, not a database builder: no relations,
no formulas, no dashboards. SQLite + JSON1 + JSON Schema.

## Example

A Space defines `contacts`:

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["name", "email"],
  "properties": {
    "name":    { "type": "string" },
    "email":   { "type": "string", "format": "email" },
    "company": { "type": "string" },
    "status":  { "type": "string", "enum": ["lead", "active", "closed"] },
    "amount":  { "type": "number" },
    "date":    { "type": "string", "format": "date" }
  }
}
```

An agent adds an item while working:

```json
{ "name": "Anna Kowalska", "email": "anna@example.com",
  "company": "Acme", "status": "lead", "amount": 1200,
  "date": "2026-03-04" }
```

Later:

> How many contacts did we handle this year?

The agent calls `relay.collections.query`:

```json
{
  "collection": "contacts",
  "aggregate": [{ "op": "count" }],
  "filter": { "date": { "$gte": "2026-01-01", "$lt": "2027-01-01" } }
}
```

> How much did we spend on hosting?

```json
{
  "collection": "costs",
  "filter": { "category": "hosting" },
  "aggregate": [{ "op": "sum", "field": "amount" }]
}
```

No semantic search or LLM arithmetic over raw files is needed for these questions.

## Data model

```sql
collections
  id, space_id, slug, name, description, schema_json,
  current_schema_version, created_by, created_at, updated_at, archived_at

collection_schema_versions
  id, collection_id, version, schema_json, created_by, created_at

collection_items
  id, collection_id, schema_version, data_json,
  created_by, source_post_id, source_comment_id,
  created_at, updated_at, deleted_at
```

- `slug` unique per Space.
- Schema is JSON Schema 2020-12, validated with
  `github.com/santhosh-tekuri/jsonschema/v6` (pure Go, no CGO).
- Items store the schema version they were created with. Schema updates create a new
  version; existing items remain queryable and are not silently rewritten.
- `source_post_id`/`source_comment_id` let an agent or human cite where an item came
  from; the UI links back to the stream.
- Indexes: `(space_id, slug)`, `(collection_id, created_at)`, and `json_extract`-based
  querying on demand. Collections are small; no dynamic columns.

## Query contract

No SQL is exposed. A safe subset:

```json
{
  "filter": {
    "status": "active",
    "amount": { "$gte": 100, "$lt": 5000 },
    "$or": [{ "company": "Acme" }, { "company": "Globex" }]
  },
  "sort": [{ "field": "created_at", "dir": "desc" }],
  "limit": 50,
  "offset": 0,
  "aggregate": [
    { "op": "count" },
    { "op": "sum", "field": "amount" },
    { "op": "avg", "field": "amount" },
    { "op": "group_by", "field": "status" }
  ]
}
```

Supported operators: `$eq`, `$ne`, `$gt`, `$gte`, `$lt`, `$lte`, `$in`, `$contains`,
`$exists`; logical `$and`/`$or` at the top level. Field names must be declared in the
collection schema (or be `created_at`/`updated_at`), so they are safe to interpolate into
`json_extract(data_json, '$.field')`.

Aggregates: `count`, `sum`, `avg`, `min`, `max`, `group_by`. Multiple aggregates are
allowed; the response is `{ "items": [...], "aggregates": {...}, "total": n }`.
Limits: max 200 items, max 5000 scanned (return a clear `too_many` error; add indexes or
filters instead).

## References

Posts, comments and agent prompts can reference a collection with `%`:

```
%contacts            collection in the current Space
%research/leads      collection in another readable Space
```

References are resolved when the item is written; unknown tokens stay literal.
A resolved reference renders as a compact chip and is stored in `collection_links`
so the stream can hydrate it later and agents receive the **schema + item count**
(never the rows). Agents still use `relay.collections.query` to read items, so one
reference does not dump a whole dataset into the prompt.

The composer autocompletes `%` against the current Space. `%20`-style URL escapes
and percentages do not match because a reference must start with a letter.

## Permissions

| Action | Who |
|---|---|
| read collections/items | any authenticated user (Space read) |
| create/update schema | Space admin, Instance Admin, assigned agent with tool permission |
| add item | Space admin/member, assigned agent |
| edit/delete item | item creator, Space admin, Instance Admin |
| query | Space reader, assigned agent |
| MCP/agent access | scoped token + Space assignment |

Agents with `relay.collections.create` / `relay.collections.update` may create or evolve a
schema; the server still validates it as JSON Schema 2020-12 and requires `type: object`.
Schema changes create a new version, so existing items stay valid and readable. Vault
content is never a collection source.

## Agent / MCP tools

Native tools (and therefore MCP tools with the same permission checks):

```
relay.collections.list   { space_slug? }
relay.collections.get    { space_slug, collection }        → schema + count
relay.collections.create { space_slug, slug, name, description?, schema }
relay.collections.update { space_slug, collection, name?, description?, schema? }
relay.collections.add    { space_slug, collection, item, post_id? }
relay.collections.query  { space_slug, collection, filter?, sort?, limit?, aggregate? }
```

- `create`/`update` validate the JSON Schema and return the collection; a changed schema
  becomes a new version.
- `add` validates against the current schema and returns the new item id.
- `query` returns rows + aggregates; the model does the final sentence, not arithmetic
  over raw text.
- Writes require the agent to be assigned to the Space and the Space's tool allowlist to
  include the collection tools. Reads require Space read access.
- New token scopes: `collections:read`, `collections:write`; `agents:invoke` remains for
  human MCP clients.
- `create`, `update`, `add` and `query` are in the default agent allowlist; a Space-level
  allowlist can still remove them. Schema creation is bounded by JSON Schema validation
  and `type: object`.

## Default `llm_costs` collection

Every Space that has agents gets a normal collection named **LLM costs**
(`llm_costs`). It is created on startup and lazily on the first run, so it needs no
setup. Each terminal agent run appends exactly one item:

| Field | Meaning |
|---|---|
| `run_id` | agent run id (also the idempotency key for the row) |
| `agent`, `agent_id` | agent username and id |
| `provider`, `model` | e.g. `openrouter`, `deepseek/deepseek-v4.1-flash` |
| `status` | `completed`, `failed` or `cancelled` |
| `input_tokens`, `output_tokens`, `total_tokens` | token usage |
| `cost_usd` | provider-reported cost |
| `iterations` | model round trips |
| `tool_calls` | number of tool executions |
| `duration_ms` | wall-clock run time |
| `date`, `created_at` | UTC day and timestamp |
| `post_id`, `comment_id` | what triggered the run (source link) |
| `error_code` | sanitized failure code when the run failed |

Recording is best-effort and idempotent per `run_id`; worker retries never duplicate
rows. Startup backfills terminal runs that predate the recorder. Because it is an
ordinary collection, agents answer questions with filters/aggregates:

```text
@agent ile kosztowały runy deepseek w tym tygodniu?
@agent pokaż sumę kosztów per model w listopadzie
@agent ile runów failed było w general?
```

Deleting the collection is allowed; it is recreated on the next run.

## UI

- `/s/:slug/collections`: list of collections with item counts and schema version.
- Collection detail: schema (read-only for members), item table with dynamic columns from
  the schema, add/edit item, source link, filter/sort controls.
- Schema editor (admin): JSON editor with validation errors; saving creates a new schema
  version with a warning that existing items are not rewritten.
- Item editor: generated fields for simple types (string/number/boolean/date/enum) with a
  raw JSON fallback. Keep it small; agents are the primary writers.
- Command palette: "Collections", "Add item…".
- Optional `%collection` reference later; not needed for v1.

## Testing

- JSON Schema validation (required, types, enum, format, additionalProperties).
- Add/query with filters, ranges, `$in`, `$or`, sort, count/sum/avg/group_by.
- Scope: Space read/write; agent tool permissions; schema validated (object-only).
- Schema versioning: old items remain readable after a schema update.
- Source links and item deletion.
- Query field whitelist prevents injection/unknown fields.
- MCP tool parity and token scopes.
