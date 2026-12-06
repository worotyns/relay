-- Email integration: inbound cursor state, deduplication/thread mapping,
-- quarantine and a durable outbound queue. Message bodies are not stored except
-- for a bounded raw copy in quarantine so an admin can retry a failed message.

ALTER TABLE users ADD COLUMN is_email_guest INTEGER NOT NULL DEFAULT 0;

-- Email-only guests cannot authenticate, but their posts need an idempotency
-- key so a crash after insert cannot duplicate a comment on retry.
ALTER TABLE comments ADD COLUMN idempotency_key TEXT;
CREATE UNIQUE INDEX idx_comments_idempotency ON comments(idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE TABLE mail_accounts (
    id                TEXT PRIMARY KEY,
    kind              TEXT NOT NULL CHECK (kind IN ('imap','pop3')),
    host              TEXT NOT NULL,
    port              INTEGER NOT NULL,
    username          TEXT NOT NULL,
    mailbox           TEXT NOT NULL DEFAULT 'INBOX',
    last_uidvalidity  INTEGER NOT NULL DEFAULT 0,
    last_uid          INTEGER NOT NULL DEFAULT 0,
    last_uidl         TEXT NOT NULL DEFAULT '',
    last_poll_at      TEXT,
    last_error        TEXT,
    created_at        TEXT NOT NULL,
    UNIQUE (kind, host, username, mailbox)
);

CREATE TABLE mail_messages (
    id           TEXT PRIMARY KEY,
    message_id   TEXT NOT NULL UNIQUE,
    account_id   TEXT REFERENCES mail_accounts(id) ON DELETE SET NULL,
    uid          TEXT NOT NULL DEFAULT '',
    from_email   TEXT NOT NULL DEFAULT '',
    subject      TEXT NOT NULL DEFAULT '',
    space_id     TEXT REFERENCES spaces(id) ON DELETE SET NULL,
    post_id      TEXT REFERENCES posts(id) ON DELETE SET NULL,
    comment_id   TEXT REFERENCES comments(id) ON DELETE SET NULL,
    status       TEXT NOT NULL DEFAULT 'processed'
                 CHECK (status IN ('processed','failed','quarantined')),
    reason       TEXT NOT NULL DEFAULT '',
    received_at  TEXT NOT NULL,
    processed_at TEXT
);
CREATE INDEX idx_mail_messages_status ON mail_messages(status, received_at DESC);
CREATE INDEX idx_mail_messages_post ON mail_messages(post_id);

CREATE TABLE mail_threads (
    message_id TEXT PRIMARY KEY,
    post_id    TEXT REFERENCES posts(id) ON DELETE CASCADE,
    comment_id TEXT REFERENCES comments(id) ON DELETE SET NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX idx_mail_threads_post ON mail_threads(post_id);

CREATE TABLE mail_outbox (
    id           TEXT PRIMARY KEY,
    user_id      TEXT REFERENCES users(id) ON DELETE SET NULL,
    to_email     TEXT NOT NULL,
    subject      TEXT NOT NULL,
    body_text    TEXT NOT NULL DEFAULT '',
    body_html    TEXT NOT NULL DEFAULT '',
    headers_json TEXT NOT NULL DEFAULT '{}',
    status       TEXT NOT NULL DEFAULT 'queued'
                 CHECK (status IN ('queued','sending','sent','failed')),
    attempts     INTEGER NOT NULL DEFAULT 0,
    available_at TEXT NOT NULL,
    last_error   TEXT,
    created_at   TEXT NOT NULL
);
CREATE INDEX idx_mail_outbox_claim ON mail_outbox(status, available_at, created_at);

CREATE TABLE mail_quarantine (
    id         TEXT PRIMARY KEY,
    message_id TEXT NOT NULL,
    from_email TEXT NOT NULL DEFAULT '',
    subject    TEXT NOT NULL DEFAULT '',
    reason     TEXT NOT NULL,
    raw_ref    TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_mail_quarantine_message ON mail_quarantine(message_id);
CREATE INDEX idx_mail_quarantine_created ON mail_quarantine(created_at DESC);
