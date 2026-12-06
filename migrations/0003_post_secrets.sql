-- Encrypted secrets attached to posts. The server stores ciphertext only; the
-- label and value live inside the OpenPGP payload.
CREATE TABLE post_secrets (
    id                TEXT PRIMARY KEY,
    post_id           TEXT NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    created_by        TEXT NOT NULL REFERENCES users(id),
    encrypted_payload TEXT NOT NULL,
    recipients_json   TEXT NOT NULL DEFAULT '[]',
    created_at        TEXT NOT NULL
);
CREATE INDEX idx_post_secrets_post ON post_secrets(post_id, created_at);
