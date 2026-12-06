-- Relay v0.3 initial schema.
-- IDs are UUIDv7 text. Timestamps are RFC3339 UTC with milliseconds.

CREATE TABLE users (
    id                TEXT PRIMARY KEY,
    email             TEXT NOT NULL,
    username          TEXT NOT NULL,
    display_name      TEXT NOT NULL,
    avatar_path       TEXT,
    user_type         TEXT NOT NULL DEFAULT 'human' CHECK (user_type IN ('human','agent')),
    status            TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','suspended')),
    is_instance_admin INTEGER NOT NULL DEFAULT 0,
    notify_json       TEXT NOT NULL DEFAULT '{}',
    created_at        TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_users_email ON users(email);
CREATE UNIQUE INDEX idx_users_username ON users(username);

CREATE TABLE sessions (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash   TEXT NOT NULL UNIQUE,
    expires_at   TEXT NOT NULL,
    created_at   TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    user_agent   TEXT NOT NULL DEFAULT '',
    ip           TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_sessions_user ON sessions(user_id);
CREATE INDEX idx_sessions_expires ON sessions(expires_at);

CREATE TABLE login_tokens (
    id         TEXT PRIMARY KEY,
    email      TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TEXT NOT NULL,
    used_at    TEXT,
    created_at TEXT NOT NULL,
    ip         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_login_tokens_email ON login_tokens(email, created_at DESC);

CREATE TABLE api_tokens (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    token_prefix TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    scopes       TEXT NOT NULL DEFAULT '[]',
    expires_at   TEXT,
    last_used_at TEXT,
    created_at   TEXT NOT NULL,
    revoked_at   TEXT
);
CREATE INDEX idx_api_tokens_user ON api_tokens(user_id);

CREATE TABLE spaces (
    id          TEXT PRIMARY KEY,
    slug        TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_by  TEXT NOT NULL REFERENCES users(id),
    created_at  TEXT NOT NULL,
    archived_at TEXT
);
CREATE INDEX idx_spaces_slug ON spaces(slug);

CREATE TABLE space_members (
    space_id   TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role       TEXT NOT NULL CHECK (role IN ('admin','member','readonly')),
    created_at TEXT NOT NULL,
    PRIMARY KEY (space_id, user_id)
);
CREATE INDEX idx_space_members_user ON space_members(user_id);

CREATE TABLE agents (
    id            TEXT PRIMARY KEY,
    user_id       TEXT NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    provider      TEXT NOT NULL DEFAULT 'openrouter',
    model         TEXT NOT NULL,
    system_prompt TEXT NOT NULL DEFAULT '',
    config_json   TEXT NOT NULL DEFAULT '{}',
    enabled       INTEGER NOT NULL DEFAULT 1,
    created_at    TEXT NOT NULL
);

CREATE TABLE space_agents (
    space_id              TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    agent_id              TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    enabled               INTEGER NOT NULL DEFAULT 1,
    tool_permissions_json TEXT NOT NULL DEFAULT '{}',
    created_at            TEXT NOT NULL,
    PRIMARY KEY (space_id, agent_id)
);

CREATE TABLE posts (
    id               TEXT PRIMARY KEY,
    space_id         TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    author_id        TEXT NOT NULL REFERENCES users(id),
    content          TEXT NOT NULL,
    idempotency_key  TEXT,
    reply_to_post_id TEXT REFERENCES posts(id) ON DELETE SET NULL,
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL,
    edited_at        TEXT,
    deleted_at       TEXT
);
CREATE INDEX idx_posts_space_timeline ON posts(space_id, created_at DESC, id DESC);
CREATE INDEX idx_posts_timeline ON posts(created_at DESC, id DESC);
CREATE INDEX idx_posts_author ON posts(author_id, created_at DESC);
CREATE UNIQUE INDEX idx_posts_idempotency ON posts(author_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE TABLE tags (
    id       TEXT PRIMARY KEY,
    space_id TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    slug     TEXT NOT NULL,
    name     TEXT NOT NULL,
    UNIQUE (space_id, slug)
);

CREATE TABLE post_tags (
    post_id TEXT NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    tag_id  TEXT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    PRIMARY KEY (post_id, tag_id)
);

CREATE TABLE comments (
    id         TEXT PRIMARY KEY,
    post_id    TEXT NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    author_id  TEXT NOT NULL REFERENCES users(id),
    parent_id  TEXT REFERENCES comments(id) ON DELETE SET NULL,
    content    TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    edited_at  TEXT,
    deleted_at TEXT
);
CREATE INDEX idx_comments_post ON comments(post_id, created_at ASC, id ASC);
CREATE INDEX idx_comments_parent ON comments(parent_id);

CREATE TABLE attachments (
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
    CHECK ((post_id IS NOT NULL) + (comment_id IS NOT NULL) + (vault_note_id IS NOT NULL) = 1)
);
CREATE INDEX idx_attachments_post ON attachments(post_id);
CREATE INDEX idx_attachments_comment ON attachments(comment_id);
CREATE INDEX idx_attachments_vault ON attachments(vault_note_id);
CREATE INDEX idx_attachments_created ON attachments(created_at);

CREATE TABLE mentions (
    id                TEXT PRIMARY KEY,
    post_id           TEXT REFERENCES posts(id) ON DELETE CASCADE,
    comment_id        TEXT REFERENCES comments(id) ON DELETE CASCADE,
    mentioned_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    actor_id          TEXT NOT NULL REFERENCES users(id),
    created_at        TEXT NOT NULL,
    CHECK ((post_id IS NOT NULL) + (comment_id IS NOT NULL) = 1)
);
CREATE INDEX idx_mentions_user ON mentions(mentioned_user_id, created_at DESC);
CREATE INDEX idx_mentions_post ON mentions(post_id);

CREATE TABLE reactions (
    id         TEXT PRIMARY KEY,
    post_id    TEXT REFERENCES posts(id) ON DELETE CASCADE,
    comment_id TEXT REFERENCES comments(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    emoji      TEXT NOT NULL,
    created_at TEXT NOT NULL,
    CHECK ((post_id IS NOT NULL) + (comment_id IS NOT NULL) = 1)
);
CREATE UNIQUE INDEX idx_reactions_post_user ON reactions(post_id, user_id, emoji)
    WHERE post_id IS NOT NULL;
CREATE UNIQUE INDEX idx_reactions_comment_user ON reactions(comment_id, user_id, emoji)
    WHERE comment_id IS NOT NULL;
CREATE INDEX idx_reactions_post ON reactions(post_id);
CREATE INDEX idx_reactions_comment ON reactions(comment_id);

CREATE TABLE user_public_keys (
    id                  TEXT PRIMARY KEY,
    user_id             TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    fingerprint         TEXT NOT NULL UNIQUE,
    public_key_armored  TEXT NOT NULL,
    label               TEXT NOT NULL DEFAULT '',
    created_at          TEXT NOT NULL,
    revoked_at          TEXT,
    replaced_by_id      TEXT REFERENCES user_public_keys(id) ON DELETE SET NULL
);
CREATE INDEX idx_user_keys_user ON user_public_keys(user_id);

CREATE TABLE vault_notes (
    id                TEXT PRIMARY KEY,
    space_id          TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    title_ciphertext  TEXT,
    current_revision  INTEGER NOT NULL DEFAULT 1,
    metadata_json     TEXT NOT NULL DEFAULT '{}',
    created_by        TEXT NOT NULL REFERENCES users(id),
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    deleted_at        TEXT
);
CREATE INDEX idx_vault_notes_space ON vault_notes(space_id, updated_at DESC);

CREATE TABLE vault_note_revisions (
    id                 TEXT PRIMARY KEY,
    note_id            TEXT NOT NULL REFERENCES vault_notes(id) ON DELETE CASCADE,
    revision           INTEGER NOT NULL,
    encrypted_payload  TEXT NOT NULL,
    encryption_version TEXT NOT NULL DEFAULT 'openpgp-v1',
    recipients_json    TEXT NOT NULL DEFAULT '[]',
    created_by         TEXT NOT NULL REFERENCES users(id),
    created_at         TEXT NOT NULL,
    UNIQUE (note_id, revision)
);
CREATE INDEX idx_vault_revisions_note ON vault_note_revisions(note_id, revision DESC);

CREATE TABLE vault_recipients (
    note_id       TEXT NOT NULL REFERENCES vault_notes(id) ON DELETE CASCADE,
    revision      INTEGER NOT NULL,
    key_fingerprint TEXT NOT NULL,
    created_at    TEXT NOT NULL,
    PRIMARY KEY (note_id, revision, key_fingerprint)
);

CREATE TABLE vault_audit_events (
    id            TEXT PRIMARY KEY,
    space_id      TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    note_id       TEXT,
    actor_id      TEXT NOT NULL REFERENCES users(id),
    event_type    TEXT NOT NULL,
    metadata_json TEXT NOT NULL DEFAULT '{}',
    created_at    TEXT NOT NULL
);
CREATE INDEX idx_vault_audit_space ON vault_audit_events(space_id, created_at DESC);

CREATE TABLE jobs (
    id           TEXT PRIMARY KEY,
    type         TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'queued'
                 CHECK (status IN ('queued','running','completed','failed','dead','cancelled')),
    attempts     INTEGER NOT NULL DEFAULT 0,
    max_attempts INTEGER NOT NULL DEFAULT 3,
    available_at TEXT NOT NULL,
    locked_until TEXT,
    locked_by    TEXT,
    last_error   TEXT,
    created_at   TEXT NOT NULL,
    finished_at  TEXT
);
CREATE INDEX idx_jobs_claim ON jobs(status, available_at, created_at);
CREATE INDEX idx_jobs_type ON jobs(type, status);

CREATE TABLE events (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    event_type   TEXT NOT NULL,
    space_id     TEXT,
    actor_id     TEXT,
    payload_json TEXT NOT NULL DEFAULT '{}',
    created_at   TEXT NOT NULL
);
CREATE INDEX idx_events_created ON events(created_at);
CREATE INDEX idx_events_space ON events(space_id, created_at);

CREATE TABLE agent_runs (
    id                 TEXT PRIMARY KEY,
    agent_id           TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    space_id           TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    trigger_post_id    TEXT REFERENCES posts(id) ON DELETE SET NULL,
    trigger_comment_id TEXT REFERENCES comments(id) ON DELETE SET NULL,
    result_post_id     TEXT REFERENCES posts(id) ON DELETE SET NULL,
    result_comment_id  TEXT REFERENCES comments(id) ON DELETE SET NULL,
    status             TEXT NOT NULL DEFAULT 'queued'
                       CHECK (status IN ('queued','running','waiting_for_tool','completed','failed','cancelled')),
    model              TEXT NOT NULL DEFAULT '',
    prompt             TEXT NOT NULL DEFAULT '',
    input_tokens       INTEGER NOT NULL DEFAULT 0,
    output_tokens      INTEGER NOT NULL DEFAULT 0,
    cost_usd           REAL NOT NULL DEFAULT 0,
    depth              INTEGER NOT NULL DEFAULT 0,
    parent_run_id      TEXT REFERENCES agent_runs(id) ON DELETE SET NULL,
    error_message      TEXT,
    started_at         TEXT,
    finished_at        TEXT,
    created_at         TEXT NOT NULL
);
CREATE INDEX idx_agent_runs_agent ON agent_runs(agent_id, created_at DESC);
CREATE INDEX idx_agent_runs_status ON agent_runs(status);
CREATE INDEX idx_agent_runs_post ON agent_runs(trigger_post_id);

CREATE TABLE agent_run_events (
    id           TEXT PRIMARY KEY,
    run_id       TEXT NOT NULL REFERENCES agent_runs(id) ON DELETE CASCADE,
    type         TEXT NOT NULL,
    payload_json TEXT NOT NULL DEFAULT '{}',
    created_at   TEXT NOT NULL
);
CREATE INDEX idx_agent_run_events_run ON agent_run_events(run_id, created_at);

CREATE TABLE push_subscriptions (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    endpoint     TEXT NOT NULL UNIQUE,
    p256dh       TEXT NOT NULL,
    auth         TEXT NOT NULL,
    user_agent   TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL,
    last_used_at TEXT
);
CREATE INDEX idx_push_subscriptions_user ON push_subscriptions(user_id);

CREATE TABLE settings (
    key        TEXT PRIMARY KEY,
    value_json TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE idempotency_keys (
    key             TEXT PRIMARY KEY,
    user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    method          TEXT NOT NULL,
    path            TEXT NOT NULL,
    response_status INTEGER NOT NULL,
    response_json   TEXT NOT NULL,
    created_at      TEXT NOT NULL
);
CREATE INDEX idx_idempotency_created ON idempotency_keys(created_at);
