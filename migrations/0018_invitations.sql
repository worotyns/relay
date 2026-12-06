-- Email invitations. An invited address bypasses the normal auth allowlist when
-- it follows the link; pending rows grant Space memberships on first login.
CREATE TABLE invitations (
    id               TEXT PRIMARY KEY,
    email            TEXT NOT NULL,
    inviter_id       TEXT NOT NULL REFERENCES users(id),
    space_slugs_json TEXT NOT NULL DEFAULT '[]',
    created_at       TEXT NOT NULL,
    expires_at       TEXT NOT NULL,
    accepted_at      TEXT
);
CREATE INDEX idx_invitations_email ON invitations(email, accepted_at);
