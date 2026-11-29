-- Spec 042: escalation. An object that opens its Nth incident inside the window opens it one
-- severity level higher. escalation_count 0 is off, which is today's behaviour.

ALTER TABLE settings ADD COLUMN escalation_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE settings ADD COLUMN escalation_window_s INTEGER NOT NULL DEFAULT 86400;
