-- Preserve the full RFC 5322 References chain so mail clients keep Relay
-- notifications in one conversation instead of starting a new thread.
ALTER TABLE mail_threads ADD COLUMN references_json TEXT NOT NULL DEFAULT '[]';
