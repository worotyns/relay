-- Drafts prepared by agents. A draft is a normal mail_cards row with draft=1;
-- it is not queued to SMTP until a human approves it. Bcc addresses are kept
-- server-side only and never exposed by the card API.
ALTER TABLE mail_cards ADD COLUMN draft INTEGER NOT NULL DEFAULT 0;
ALTER TABLE mail_cards ADD COLUMN bcc_json TEXT NOT NULL DEFAULT '[]';
CREATE INDEX idx_mail_cards_draft ON mail_cards(draft, created_at);
