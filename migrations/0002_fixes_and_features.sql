-- Fix attachments: an upload starts ownerless and is attached to a post/comment
-- later. The original CHECK required exactly one owner, which made POST /media
-- fail with a constraint violation. Also add pinning and thread watches.

CREATE TABLE attachments_new (
    id             TEXT PRIMARY KEY,
    uploaded_by    TEXT NOT NULL REFERENCES users(id),
    post_id        TEXT REFERENCES posts(id) ON DELETE CASCADE,
    comment_id     TEXT REFERENCES comments(id) ON DELETE CASCADE,
    vault_note_id  TEXT,
    vault_revision INTEGER,
    storage_key    TEXT NOT NULL UNIQUE,
    filename       TEXT NOT NULL,
    mime_type      TEXT NOT NULL,
    size_bytes     INTEGER NOT NULL,
    metadata_json  TEXT NOT NULL DEFAULT '{}',
    encrypted      INTEGER NOT NULL DEFAULT 0,
    created_at     TEXT NOT NULL,
    CHECK ((post_id IS NOT NULL) + (comment_id IS NOT NULL) + (vault_note_id IS NOT NULL) <= 1)
);

INSERT INTO attachments_new
    (id,uploaded_by,post_id,comment_id,vault_note_id,vault_revision,storage_key,
     filename,mime_type,size_bytes,metadata_json,encrypted,created_at)
SELECT id,uploaded_by,post_id,comment_id,vault_note_id,vault_revision,storage_key,
       filename,mime_type,size_bytes,metadata_json,encrypted,created_at
FROM attachments;

DROP TABLE attachments;
ALTER TABLE attachments_new RENAME TO attachments;

CREATE INDEX idx_attachments_post ON attachments(post_id);
CREATE INDEX idx_attachments_comment ON attachments(comment_id);
CREATE INDEX idx_attachments_vault ON attachments(vault_note_id);
CREATE INDEX idx_attachments_created ON attachments(created_at);

ALTER TABLE posts ADD COLUMN pinned_at TEXT;
ALTER TABLE posts ADD COLUMN pinned_by TEXT REFERENCES users(id);
CREATE INDEX idx_posts_pinned ON posts(space_id, pinned_at DESC)
    WHERE pinned_at IS NOT NULL;

CREATE TABLE post_watches (
    post_id    TEXT NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    PRIMARY KEY (post_id, user_id)
);
CREATE INDEX idx_post_watches_user ON post_watches(user_id, created_at DESC);
