-- Spec 020: a host can be disabled (not monitored, kept in the inventory) and can be marked as one
-- that is normally stopped (a guest that starts on demand).
ALTER TABLE hosts ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE hosts ADD COLUMN stopped_normal INTEGER NOT NULL DEFAULT 0;
