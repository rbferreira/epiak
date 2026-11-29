-- Spec 014: how long a check must pass before its incident closes, the mirror of confirm_s.
-- 0 is off: the first passing result closes the incident, as before.

ALTER TABLE checks ADD COLUMN recover_s INTEGER NOT NULL DEFAULT 0 CHECK (recover_s BETWEEN 0 AND 3600);
