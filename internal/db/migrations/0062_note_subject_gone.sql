-- Review of 2026-12-22: the day a note's subject was first found missing, so that a note a person
-- wrote or confirmed is archived for it only when the subject stays missing on three nights.
-- Cleared as soon as the subject is found again; not part of the note a night can undo.
ALTER TABLE agent_notes ADD COLUMN gone_since TEXT;
