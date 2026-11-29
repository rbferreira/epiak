-- Spec 055: public status pages. A page is published by an administrator and reached by a secret
-- link; only the hash of the secret is kept (Principle VI), so a revoked or rotated link stops
-- working on the next request. A page may also be "open": served without the secret at /status;
-- at most one live page is.

CREATE TABLE status_pages (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    slug_hash  TEXT    UNIQUE, -- SHA-256 of the link's secret, hex; null once revoked, or before a link exists
    open       INTEGER NOT NULL DEFAULT 0 CHECK (open IN (0, 1)),
    created_by TEXT    NOT NULL,
    created_at TEXT    NOT NULL,
    updated_at TEXT    NOT NULL,
    revoked_at TEXT
);
CREATE UNIQUE INDEX status_pages_live_name ON status_pages (name) WHERE revoked_at IS NULL;
CREATE UNIQUE INDEX status_pages_one_open ON status_pages (open) WHERE open = 1 AND revoked_at IS NULL;

CREATE TABLE status_page_entries (
    id           INTEGER PRIMARY KEY,
    page_id      INTEGER NOT NULL REFERENCES status_pages (id) ON DELETE CASCADE,
    kind         TEXT    NOT NULL CHECK (kind IN ('host', 'check', 'label')),
    ref          TEXT    NOT NULL, -- a host name, a check id, or key=value
    display_name TEXT    NOT NULL CHECK (length(display_name) BETWEEN 1 AND 60),
    position     INTEGER NOT NULL
);
CREATE INDEX status_page_entries_page ON status_page_entries (page_id, position);
