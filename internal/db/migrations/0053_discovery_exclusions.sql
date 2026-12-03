-- Spec 106: addresses discovery never scans (ADR-0018). Each row is one entry as the administrator
-- wrote it (an address, a range of addresses or a network), with its first and last address as
-- numbers so that matching never parses text. Overlapping entries are allowed.
CREATE TABLE discovery_exclusions (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    entry      TEXT    NOT NULL UNIQUE,
    kind       TEXT    NOT NULL CHECK (kind IN ('address', 'range', 'network')),
    first_addr INTEGER NOT NULL,
    last_addr  INTEGER NOT NULL CHECK (last_addr >= first_addr),
    note       TEXT    NOT NULL DEFAULT '',
    version    INTEGER NOT NULL DEFAULT 1,
    created_by TEXT    NOT NULL DEFAULT '',
    created_at TEXT    NOT NULL,
    updated_at TEXT    NOT NULL
);

-- How many addresses the last scan of a range left out because they are excluded.
ALTER TABLE discovery_ranges ADD COLUMN last_scan_skipped INTEGER NOT NULL DEFAULT 0;
