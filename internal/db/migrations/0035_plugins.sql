-- Spec 067: plugins (ADR-0017). One row per installed module; the module itself stays in the data
-- directory (plugins/<name>.wasm, next to its optional <name>.wasm.sig). Like spec 012's
-- coolify_instances, plus the link a host keeps to the plugin that reads it.

CREATE TABLE plugins (
    id             INTEGER PRIMARY KEY,
    name           TEXT    NOT NULL UNIQUE,
    module_version TEXT    NOT NULL,           -- describe.version
    title          TEXT    NOT NULL DEFAULT '',
    sha256         TEXT    NOT NULL,           -- of the module file, to notice a replaced one
    official       INTEGER NOT NULL DEFAULT 0, -- the signature verified against the project key
    source         TEXT    NOT NULL DEFAULT 'upload' CHECK (source IN ('upload', 'folder')),
    describe       TEXT    NOT NULL,           -- the answer of describe, JSON
    settings       TEXT    NOT NULL DEFAULT '{}', -- non-secret values, JSON
    secrets        BLOB,                       -- the secret values as one sealed JSON object (ADR-0007)
    approved_hosts TEXT    NOT NULL DEFAULT '[]', -- JSON array of host:port
    acknowledged   INTEGER NOT NULL DEFAULT 0, -- the administrator read the unofficial notice
    memory_mib     INTEGER NOT NULL DEFAULT 64  CHECK (memory_mib BETWEEN 16 AND 256),
    timeout_s      INTEGER NOT NULL DEFAULT 30  CHECK (timeout_s BETWEEN 1 AND 300),
    interval_s     INTEGER NOT NULL DEFAULT 60  CHECK (interval_s BETWEEN 30 AND 3600),
    http_cap_mib   INTEGER NOT NULL DEFAULT 4   CHECK (http_cap_mib BETWEEN 1 AND 16),
    active         INTEGER NOT NULL DEFAULT 0,
    version        INTEGER NOT NULL DEFAULT 1,
    created_at     TEXT    NOT NULL,
    updated_at     TEXT    NOT NULL
);

ALTER TABLE hosts ADD COLUMN plugin_id INTEGER REFERENCES plugins (id) ON DELETE SET NULL;
ALTER TABLE hosts ADD COLUMN plugin_object TEXT;       -- the object's id, stable within the plugin
ALTER TABLE hosts ADD COLUMN plugin_created INTEGER NOT NULL DEFAULT 0; -- 1: the plugin's sync made it
ALTER TABLE hosts ADD COLUMN plugin_parent TEXT;       -- the host the sync put in depends_on
CREATE UNIQUE INDEX hosts_plugin ON hosts (plugin_id, plugin_object) WHERE plugin_object IS NOT NULL;
