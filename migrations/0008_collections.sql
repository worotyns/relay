-- Collections: small, schema-backed datasets owned by a Space.
-- Items keep the schema version they were created with; schema edits append a
-- new version instead of rewriting existing rows.

CREATE TABLE collections (
    id                     TEXT PRIMARY KEY,
    space_id               TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    slug                   TEXT NOT NULL,
    name                   TEXT NOT NULL,
    description            TEXT NOT NULL DEFAULT '',
    schema_json            TEXT NOT NULL,
    current_schema_version INTEGER NOT NULL DEFAULT 1,
    created_by             TEXT NOT NULL REFERENCES users(id),
    created_at             TEXT NOT NULL,
    updated_at             TEXT NOT NULL,
    archived_at            TEXT
);
CREATE UNIQUE INDEX idx_collections_space_slug ON collections(space_id, slug);
CREATE INDEX idx_collections_space ON collections(space_id, archived_at);

CREATE TABLE collection_schema_versions (
    id            TEXT PRIMARY KEY,
    collection_id TEXT NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    version       INTEGER NOT NULL,
    schema_json   TEXT NOT NULL,
    created_by    TEXT NOT NULL REFERENCES users(id),
    created_at    TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_collection_versions_collection ON collection_schema_versions(collection_id, version);

CREATE TABLE collection_items (
    id                TEXT PRIMARY KEY,
    collection_id     TEXT NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    schema_version    INTEGER NOT NULL,
    data_json         TEXT NOT NULL,
    created_by        TEXT NOT NULL REFERENCES users(id),
    source_post_id    TEXT REFERENCES posts(id) ON DELETE SET NULL,
    source_comment_id TEXT REFERENCES comments(id) ON DELETE SET NULL,
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    deleted_at        TEXT
);
CREATE INDEX idx_collection_items_created ON collection_items(collection_id, created_at);
CREATE INDEX idx_collection_items_post ON collection_items(source_post_id);
CREATE INDEX idx_collection_items_comment ON collection_items(source_comment_id);
