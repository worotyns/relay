# Moving a post to another Space

A top-level post can be moved between Spaces without deleting its thread. This is a
small curation tool, not a cross-Space merge.

## Rules

- Only top-level posts move; comments always follow their post.
- Moving is allowed for:
  - the post author, if they can write in the target Space;
  - a Space admin of the source **and** the target;
  - an Instance Admin.
- If the post carries encrypted post secrets, **block the move** by default: secret
  recipients were chosen for the source Space and moving could expose ciphertext to
  members who were never recipients. Delete/recreate secrets first, or add an explicit
  re-encryption flow later.
- Archived posts must be restored before moving. Pinned state is cleared on move.
- Tags are Space-scoped: map the same slug into the target Space (create if needed) and
  link the post to the new tag rows.
- Attachments, mentions, comments, reactions and agent-run references stay intact.
- Existing agent runs are historical and do not re-run. Future mentions in the new Space
  resolve against its assignments.
- The post's canonical Space changes; old links should redirect to the new
  `/s/<target>/p/<id>` and the API always resolves `post.space`.

## API

```http
POST /api/v1/posts/:id/move  { "space_slug": "project-alpha" } → Post
```

The response is the updated post; an SSE `post.moved` event carries
`{post_id, from_space_id, to_space_id}` so clients invalidate both streams and the
thread query. Also emit a normal `space.updated`/`post.updated` where useful.

## Data changes

- `posts.space_id` updated in a transaction.
- `post_tags` rebuilt for the target Space.
- `pinned_at/pinned_by` cleared.
- `archived_at/archived_by` must be null.
- `events`: `post.moved` with actor, old/new Space.
- No duplicate post row; ID stays stable.

## UI

- Post menu → **Move to Space…** for allowed users.
- Compact dialog listing Spaces the user can write to; current Space shown as disabled.
- If the post has secrets, show an explanatory error instead of the picker.
- After a move, the client navigates to the new Space thread (or shows a toast if in a
  list).

## Tests

- Author/admin move; non-member target rejected.
- Comments/tags/attachments survive; tags recreated in target.
- Pinned cleared; archived move rejected; post with secrets rejected.
- `post.moved` invalidates both Space streams.
- Old URL resolves/redirects to the canonical Space.
