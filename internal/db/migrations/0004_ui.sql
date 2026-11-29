-- Spec 004: the user's UTC switch, pinned charts and panel accesses. data-model.md of
-- specs/004-web-ui.

ALTER TABLE users ADD COLUMN utc INTEGER NOT NULL DEFAULT 0;

CREATE TABLE pinned_charts (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title      TEXT    NOT NULL CHECK (length(title) BETWEEN 1 AND 100),
    kind       TEXT    NOT NULL CHECK (kind IN ('host', 'query')),
    host       TEXT,
    chart      TEXT    CHECK (chart IN ('cpu', 'memory', 'filesystems', 'disk', 'network', 'load')),
    expr       TEXT    CHECK (length(expr) <= 4000),
    unit       TEXT    CHECK (unit IN ('none', 'percent', 'bytes', 'bytes_per_second', 'seconds')),
    period     TEXT    NOT NULL CHECK (period IN ('1h', '6h', '24h', '7d', '30d', '1y', '5y')),
    position   INTEGER NOT NULL,
    version    INTEGER NOT NULL DEFAULT 1,
    created_at TEXT    NOT NULL,
    CHECK ((kind = 'host' AND host IS NOT NULL AND chart IS NOT NULL AND expr IS NULL AND unit IS NULL)
        OR (kind = 'query' AND expr IS NOT NULL AND unit IS NOT NULL AND host IS NULL AND chart IS NULL))
);
CREATE INDEX pinned_charts_user ON pinned_charts (user_id, position);

CREATE TABLE panels (
    id              INTEGER PRIMARY KEY,
    name            TEXT    NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    created_by      TEXT    NOT NULL,
    created_at      TEXT    NOT NULL,
    code_hash       TEXT    UNIQUE, -- SHA-256 of the one-time code, hex; null once claimed
    code_expires_at TEXT    NOT NULL,
    token_hash      TEXT    UNIQUE, -- SHA-256 of the panel session's token, hex
    claimed_at      TEXT,
    last_seen_at    TEXT,
    revoked_at      TEXT
);
-- A name is unique among the panels not revoked.
CREATE UNIQUE INDEX panels_live_name ON panels (name) WHERE revoked_at IS NULL;
