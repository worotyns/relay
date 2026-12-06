-- Artifacts are durable Markdown documents that live beside the stream.
-- They are plaintext shared knowledge, versioned on every save and referenced
-- from posts/comments/other artifacts with $slug.md.

CREATE TABLE artifacts (
    id               TEXT PRIMARY KEY,
    space_id         TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    slug             TEXT NOT NULL,
    title            TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    current_revision INTEGER NOT NULL DEFAULT 1,
    created_by       TEXT NOT NULL REFERENCES users(id),
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL,
    archived_at      TEXT,
    deleted_at       TEXT,
    UNIQUE (space_id, slug)
);
CREATE INDEX idx_artifacts_space ON artifacts(space_id, updated_at DESC);
CREATE INDEX idx_artifacts_slug ON artifacts(space_id, slug);

CREATE TABLE artifact_revisions (
    id         TEXT PRIMARY KEY,
    artifact_id TEXT NOT NULL REFERENCES artifacts(id) ON DELETE CASCADE,
    revision   INTEGER NOT NULL,
    content_md TEXT NOT NULL,
    created_by TEXT NOT NULL REFERENCES users(id),
    created_at TEXT NOT NULL,
    UNIQUE (artifact_id, revision)
);
CREATE INDEX idx_artifact_revisions_artifact ON artifact_revisions(artifact_id, revision DESC);

CREATE TABLE artifact_links (
    source_type TEXT NOT NULL CHECK (source_type IN ('post','comment','artifact')),
    source_id   TEXT NOT NULL,
    artifact_id TEXT NOT NULL REFERENCES artifacts(id) ON DELETE CASCADE,
    created_at  TEXT NOT NULL,
    PRIMARY KEY (source_type, source_id, artifact_id)
);
CREATE INDEX idx_artifact_links_artifact ON artifact_links(artifact_id, created_at DESC);
CREATE INDEX idx_artifact_links_source ON artifact_links(source_type, source_id);

-- Rebuild attachments to add artifact ownership. The single-owner rule stays
-- permissive (<=1) because uploads start ownerless before being attached.
CREATE TABLE attachments_new (
    id             TEXT PRIMARY KEY,
    uploaded_by    TEXT NOT NULL REFERENCES users(id),
    post_id        TEXT REFERENCES posts(id) ON DELETE CASCADE,
    comment_id     TEXT REFERENCES comments(id) ON DELETE CASCADE,
    vault_note_id  TEXT,
    vault_revision INTEGER,
    artifact_id    TEXT REFERENCES artifacts(id) ON DELETE CASCADE,
    storage_key    TEXT NOT NULL UNIQUE,
    filename       TEXT NOT NULL,
    mime_type      TEXT NOT NULL,
    size_bytes     INTEGER NOT NULL,
    metadata_json  TEXT NOT NULL DEFAULT '{}',
    encrypted      INTEGER NOT NULL DEFAULT 0,
    created_at     TEXT NOT NULL,
    CHECK ((post_id IS NOT NULL) + (comment_id IS NOT NULL) +
           (vault_note_id IS NOT NULL) + (artifact_id IS NOT NULL) <= 1)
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
CREATE INDEX idx_attachments_artifact ON attachments(artifact_id);
CREATE INDEX idx_attachments_created ON attachments(created_at);
