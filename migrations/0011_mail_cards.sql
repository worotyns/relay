-- Metadata for emails sent from Relay. The stream post/comment renders as a
-- card; status is updated by the mail outbox worker.
CREATE TABLE mail_cards (
    id              TEXT PRIMARY KEY,
    post_id         TEXT REFERENCES posts(id) ON DELETE CASCADE,
    comment_id      TEXT REFERENCES comments(id) ON DELETE CASCADE,
    created_by      TEXT NOT NULL REFERENCES users(id),
    to_json         TEXT NOT NULL DEFAULT '[]',
    cc_json         TEXT NOT NULL DEFAULT '[]',
    bcc_count       INTEGER NOT NULL DEFAULT 0,
    subject         TEXT NOT NULL,
    body_md         TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'queued'
                    CHECK (status IN ('queued','sent','failed')),
    outbox_ids_json TEXT NOT NULL DEFAULT '[]',
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    CHECK ((post_id IS NOT NULL) + (comment_id IS NOT NULL) = 1)
);
CREATE UNIQUE INDEX idx_mail_cards_post ON mail_cards(post_id) WHERE post_id IS NOT NULL;
CREATE UNIQUE INDEX idx_mail_cards_comment ON mail_cards(comment_id) WHERE comment_id IS NOT NULL;
