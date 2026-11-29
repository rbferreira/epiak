-- Spec 012: Coolify instances, read through their API, and a host's link to the instance that reads
-- it. Mirrors spec 005's proxmox_clusters and the proxmox_* columns of hosts.

CREATE TABLE coolify_instances (
    id              INTEGER PRIMARY KEY,
    name            TEXT    NOT NULL UNIQUE,
    url             TEXT    NOT NULL,
    secret          BLOB    NOT NULL, -- the API token, sealed (Principle VI)
    tls_fingerprint TEXT,
    tls_ca_pem      TEXT,
    interval_s      INTEGER NOT NULL DEFAULT 60 CHECK (interval_s BETWEEN 30 AND 600),
    enabled         INTEGER NOT NULL DEFAULT 1,
    version         INTEGER NOT NULL DEFAULT 1,
    created_at      TEXT    NOT NULL,
    updated_at      TEXT    NOT NULL
);

ALTER TABLE hosts ADD COLUMN coolify_instance_id INTEGER REFERENCES coolify_instances (id) ON DELETE SET NULL;
ALTER TABLE hosts ADD COLUMN coolify_id TEXT;      -- server/<uuid>, application/<uuid>, service/<uuid>, database/<uuid>
ALTER TABLE hosts ADD COLUMN coolify_created INTEGER NOT NULL DEFAULT 0; -- 1: the reader made it
ALTER TABLE hosts ADD COLUMN coolify_parent TEXT;  -- the server host the reader put in depends_on
ALTER TABLE hosts ADD COLUMN coolify_ran INTEGER NOT NULL DEFAULT 0; -- the reader has seen it running
CREATE UNIQUE INDEX hosts_coolify ON hosts (coolify_instance_id, coolify_id) WHERE coolify_id IS NOT NULL;
