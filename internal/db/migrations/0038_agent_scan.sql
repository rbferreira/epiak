-- Spec 070: scanning from the agent (ADR-0018). Whether an agent announced it can scan; who scans a
-- range (the server, or the agent of a host); why a scan was skipped; and which agent last scanned a
-- device. A range whose agent's host is removed keeps scan_from = 'agent' with no host: nobody scans
-- it, and the server never takes it over silently.

ALTER TABLE agents ADD COLUMN can_scan INTEGER NOT NULL DEFAULT 0;

ALTER TABLE discovery_ranges ADD COLUMN scan_from        TEXT    NOT NULL DEFAULT 'server' CHECK (scan_from IN ('server', 'agent'));
ALTER TABLE discovery_ranges ADD COLUMN agent_host_id    INTEGER REFERENCES hosts(id) ON DELETE SET NULL;
ALTER TABLE discovery_ranges ADD COLUMN last_skip_at     TEXT    NOT NULL DEFAULT '';
ALTER TABLE discovery_ranges ADD COLUMN last_skip_reason TEXT    NOT NULL DEFAULT '';

ALTER TABLE discovery_devices ADD COLUMN scanned_by_host_id INTEGER REFERENCES hosts(id) ON DELETE SET NULL;
