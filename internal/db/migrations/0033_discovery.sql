-- Spec 065: network discovery, part 1 (ADR-0018). The settings (one row), the ranges an
-- administrator registered, and the devices the scans found.

CREATE TABLE discovery_settings (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    pace        TEXT    NOT NULL DEFAULT 'normal' CHECK (pace IN ('quiet', 'normal', 'fast')),
    port_list   TEXT    NOT NULL DEFAULT 'short' CHECK (port_list IN ('short', 'long')),
    extra_ports TEXT    NOT NULL DEFAULT '[]', -- JSON array of ports
    version     INTEGER NOT NULL DEFAULT 1,
    updated_at  TEXT    NOT NULL DEFAULT '',
    updated_by  TEXT    NOT NULL DEFAULT ''
);
INSERT INTO discovery_settings (id) VALUES (1);

CREATE TABLE discovery_ranges (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    name             TEXT    NOT NULL UNIQUE,
    cidr             TEXT    NOT NULL UNIQUE,
    schedule_enabled INTEGER NOT NULL DEFAULT 0,
    interval_s       INTEGER NOT NULL DEFAULT 3600,
    version          INTEGER NOT NULL DEFAULT 1,
    created_at       TEXT    NOT NULL,
    updated_at       TEXT    NOT NULL,
    last_scan_at     TEXT,
    last_scan_found  INTEGER,
    last_scan_s      INTEGER,
    last_scan_error  TEXT
);

CREATE TABLE discovery_devices (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    address    TEXT    NOT NULL UNIQUE,
    range_id   INTEGER REFERENCES discovery_ranges(id) ON DELETE SET NULL,
    names      TEXT    NOT NULL DEFAULT '[]', -- JSON array
    mac        TEXT    NOT NULL DEFAULT '',
    ports      TEXT    NOT NULL DEFAULT '[]', -- JSON array of open ports
    pingable   INTEGER NOT NULL DEFAULT 0,
    first_seen TEXT    NOT NULL,
    last_seen  TEXT    NOT NULL,
    state      TEXT    NOT NULL DEFAULT '' CHECK (state IN ('', 'known', 'ignored')),
    host_id    INTEGER REFERENCES hosts(id) ON DELETE SET NULL
);
CREATE INDEX discovery_devices_last_seen ON discovery_devices (last_seen);
