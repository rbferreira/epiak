-- Spec 046: the external heartbeat (dead man's switch). Off by default; while on, Epiak pings the
-- administrator's URL every interval when its engine loop is running.

ALTER TABLE settings ADD COLUMN heartbeat_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE settings ADD COLUMN heartbeat_url TEXT NOT NULL DEFAULT '';
ALTER TABLE settings ADD COLUMN heartbeat_interval_s INTEGER NOT NULL DEFAULT 60;
