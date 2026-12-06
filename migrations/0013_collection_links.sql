-- References from posts/comments to schema-backed collections. The source
-- text uses `%collection` or `%space/collection`; unresolved refs stay literal.
CREATE TABLE collection_links (
    source_type   TEXT NOT NULL CHECK (source_type IN ('post','comment')),
    source_id     TEXT NOT NULL,
    collection_id TEXT NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    created_at    TEXT NOT NULL,
    PRIMARY KEY (source_type, source_id, collection_id)
);
CREATE INDEX idx_collection_links_collection ON collection_links(collection_id, created_at DESC);
CREATE INDEX idx_collection_links_source ON collection_links(source_type, source_id);
