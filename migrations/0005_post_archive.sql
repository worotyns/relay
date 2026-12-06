-- Archive hides a post from normal timelines without deleting it or its thread.
ALTER TABLE posts ADD COLUMN archived_at TEXT;
ALTER TABLE posts ADD COLUMN archived_by TEXT REFERENCES users(id);
CREATE INDEX idx_posts_archived ON posts(space_id, archived_at DESC)
    WHERE archived_at IS NOT NULL;
