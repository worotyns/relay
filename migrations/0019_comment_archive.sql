-- Comments can be archived by their author or a Space admin. Archived comments
-- and their replies disappear from the normal thread but stay restorable.
ALTER TABLE comments ADD COLUMN archived_at TEXT;
ALTER TABLE comments ADD COLUMN archived_by TEXT REFERENCES users(id);
