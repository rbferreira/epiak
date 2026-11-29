-- Spec 058: remote-write ingestion from a Prometheus. Off by default, which is today's behaviour;
-- the cap is the most series one source (an API token) may keep active.

ALTER TABLE settings ADD COLUMN remote_write_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE settings ADD COLUMN remote_write_series_cap INTEGER NOT NULL DEFAULT 10000;
