-- Per-Space reaction palette. Values are symbolic names (heart, fire, ...) or
-- literal emoji; the client maps names to glyphs.
ALTER TABLE spaces ADD COLUMN reaction_emojis_json TEXT NOT NULL
    DEFAULT '["heart","thumbsup","tada","eyes","fire","rocket","check","laugh","thinking","bug"]';
