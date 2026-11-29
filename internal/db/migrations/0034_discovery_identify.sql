-- Spec 066: network discovery, part 2 (ADR-0018). The two switches and the state of the vendor
-- download; what a person edited on a device (kept apart from what scans find); the new-device
-- record; IPv6 neighbors; and the rules that create hosts.

ALTER TABLE discovery_settings ADD COLUMN oui_enabled     INTEGER NOT NULL DEFAULT 0;
ALTER TABLE discovery_settings ADD COLUMN passive_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE discovery_settings ADD COLUMN oui_updated_at  TEXT    NOT NULL DEFAULT '';
ALTER TABLE discovery_settings ADD COLUMN oui_entries     INTEGER NOT NULL DEFAULT 0;
ALTER TABLE discovery_settings ADD COLUMN oui_error       TEXT    NOT NULL DEFAULT '';
ALTER TABLE discovery_settings ADD COLUMN oui_error_at    TEXT    NOT NULL DEFAULT '';

-- A person's edits: empty means "not edited". A scan never writes them.
ALTER TABLE discovery_devices ADD COLUMN vendor_edit TEXT    NOT NULL DEFAULT '';
ALTER TABLE discovery_devices ADD COLUMN name_edit   TEXT    NOT NULL DEFAULT '';
ALTER TABLE discovery_devices ADD COLUMN type_edit   TEXT    NOT NULL DEFAULT '';
-- new_at is when the device was first seen with an address and a MAC never seen before (empty for
-- older rows); fresh keeps it highlighted until someone opens or marks it.
ALTER TABLE discovery_devices ADD COLUMN new_at      TEXT    NOT NULL DEFAULT '';
ALTER TABLE discovery_devices ADD COLUMN fresh       INTEGER NOT NULL DEFAULT 0;
-- The name of the rule that made the device's host.
ALTER TABLE discovery_devices ADD COLUMN rule        TEXT    NOT NULL DEFAULT '';
-- IPv6 addresses of the neighbor table with this device's MAC (JSON array).
ALTER TABLE discovery_devices ADD COLUMN ipv6        TEXT    NOT NULL DEFAULT '[]';
-- A device that was ever made a host, by hand or by a rule: a rule never makes it one again.
ALTER TABLE discovery_devices ADD COLUMN adopted     INTEGER NOT NULL DEFAULT 0;
UPDATE discovery_devices SET adopted = 1 WHERE host_id IS NOT NULL;
CREATE INDEX discovery_devices_mac ON discovery_devices (mac) WHERE mac <> '';

CREATE TABLE discovery_rules (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT    NOT NULL UNIQUE,
    range_id   INTEGER REFERENCES discovery_ranges(id) ON DELETE CASCADE,
    ports      TEXT    NOT NULL DEFAULT '[]', -- JSON array: every one must be open
    vendor     TEXT    NOT NULL DEFAULT '',   -- a word the vendor contains, any case
    package    TEXT    NOT NULL DEFAULT '',   -- a host package, or none
    labels     TEXT    NOT NULL DEFAULT '{}', -- JSON object
    enabled    INTEGER NOT NULL DEFAULT 1,
    version    INTEGER NOT NULL DEFAULT 1,
    created_at TEXT    NOT NULL,
    updated_at TEXT    NOT NULL
);
