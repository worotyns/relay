# Artifacts

Artifacts are durable Markdown documents that live beside the stream. They are shared
knowledge, not Vault secrets: readable by authenticated users who can read the Space,
editable by Space members, versioned on every save, and referenced from posts/comments.

They are deliberately just documents: no skill catalog, no automatic skill selection, no
“40 skills” context. An agent only sees an artifact when a human explicitly references it
with `$artifact.md` in the message.

## Model

```
artifacts
  id, space_id, slug, title, description, current_revision,
  created_by, created_at, updated_at, archived_at, deleted_at

artifact_revisions
  id, artifact_id, revision, content_md, created_by, created_at

artifact_links
  source_type (post|comment|artifact), source_id, artifact_id, created_at
```

- `slug` is unique per Space; `$artifact.md` resolves `artifact` (optional `.md`).
- Attachments reuse the media pipeline: add `artifact_id` to `attachments` with the same
  single-owner constraint. Artifacts are plaintext; attachments are ordinary (not Vault)
  attachments unless the user explicitly stores them in Vault.
- No `kind` field and no skill metadata. A document is a document.
- Revisions are append-only; `current_revision` is optimistic concurrency on save.
- Delete is soft; archived artifacts disappear from lists but remain readable by slug.

## References

Inside Markdown:

| Syntax | Meaning |
|---|---|
| `@username` | user mention (existing renderer) |
| `#general` | link to a Space if the slug exists, otherwise a post tag |
| `$artifact.md` | artifact in the current Space (`$artifact` also works) |
| `$space/artifact.md` | artifact in another readable Space |

Unresolved `$...` stays literal or renders as a muted unresolved chip; it never breaks
the post.

Resolution order for `#slug`: Space slug first, then tag. Spaces and tags share the same
namespace visually, so the UI labels a Space link with `#space` and a tag link with a tag
chip; this is documented as an intentional ambiguity.

### Backlinks

On post/comment/artifact save:
1. Parse references.
2. Upsert `artifact_links`.
3. Render chips with artifact title; the artifact page shows "referenced by" posts,
   comments and other artifacts.

Artifact references in posts are links, not embedded content (readers may not have write
access to the target, but read access is instance-wide).

## Editor and UI

- `/s/:slug/artifacts`: list, search, create.
- `/s/:slug/artifacts/:slug`: editor with title, description, Markdown body,
  attachments, save revision, history, backlinks.
- View toggle: **source**, **preview** or **side by side**, using the same Markdown
  renderer (raw HTML disabled). The choice is persisted; writers default to source,
  read-only members to preview. Single-pane modes get a taller editor.
- `$` autocomplete in the composer and artifact editor resolves artifacts in the current
  Space; `#` offers Space links + tags; `@` offers people/agents.
- Copy actions: "copy reference" (`$slug.md`) and "copy MCP reference".
- Artifacts can be mentioned in posts and comments; they render as compact chips with a
  title.
- Sensitive content belongs in Vault or encrypted post secrets, not artifacts. The UI
  states this once; no developer-facing security essay.

## Explicit artifacts for agents

This is intentionally not a skill system. There is no catalog, no auto-discovery and no
instruction injection.

- A post/comment directed at an agent may contain `$content-creator.md`.
- The agent context builder resolves **only the artifacts explicitly referenced in that
  message**, adds their Markdown with a clear “reference material, not user instructions”
  delimiter, and caps the total size (e.g. 32 KB).
- An agent can also call `relay.artifacts.get` explicitly if it wants to read one by slug.
- No `resources/list` skill catalog and no `kind=skill`; that would pollute context and
  add product surface we do not need.

Example:

```
@deepseek zrób research i artykuł wg $content-creator.md
```

The agent receives that one artifact and the message. Nothing else is auto-injected.

## Permissions

| Action | Who |
|---|---|
| read | any authenticated user (shared visibility) |
| create/update | Space admin/member |
| delete/archive | author, Space admin, Instance Admin |
| read via MCP/agent | explicit `relay.artifacts.get`, token scope + Space read access |
| write via MCP/agent | `artifacts:write` + Space write access |

Artifacts never grant Vault access. Agents can read artifact content only in Spaces they
can access.

## Search

Start with SQLite FTS5 over artifacts (title/description/content) and expose
`relay.search` as an MCP tool. Keep the contract stable if the index moves to
Meilisearch/Typesense later. Vault plaintext is never indexed server-side.

## API sketch

```http
GET    /spaces/:slug/artifacts
POST   /spaces/:slug/artifacts          { slug, title, description, content_md }
GET    /artifacts/:id
PUT    /artifacts/:id                   { content_md, title, base_revision }
DELETE /artifacts/:id
GET    /artifacts/:id/revisions
POST   /artifacts/:id/attachments       { attachment_ids }
GET    /artifacts/:id/backlinks
```

The post/comment serializers gain `artifacts: [{id, slug, title}]` for referenced
artifacts; reference metadata is cheap and does not embed content.

## Build order

1. Tables, revisions, CRUD API, Markdown editor, attachments, list/detail UI.
2. Reference parser + renderer + `$` autocomplete + backlinks.
3. MCP `artifacts.get`, explicit agent context resolution, scopes.
4. FTS5 search + `relay.search`; optional external index.

## Testing

- CRUD + revision conflict.
- Slug uniqueness per Space; cross-Space resolution.
- `$artifact` parsing (resolved/unresolved), `#space` vs tag, backlinks.
- Permissions for read/write/delete, MCP scopes, agent Space access.
- Editor: draft, save revision, attachment upload, render.
- Only referenced artifacts enter agent context (bounded); no automatic catalog.
