-- Spec 005: a host's package and how it was chosen, its link to a Proxmox VE cluster, per-host
-- threshold values, and the clusters. data-model.md of specs/005-monitoring-packages.

CREATE TABLE proxmox_clusters (
    id              INTEGER PRIMARY KEY,
    name            TEXT    NOT NULL UNIQUE,
    url             TEXT    NOT NULL,
    token_id        TEXT    NOT NULL,
    secret          BLOB    NOT NULL, -- sealed (Principle VI)
    tls_fingerprint TEXT,
    tls_ca_pem      TEXT,
    interval_s      INTEGER NOT NULL DEFAULT 60 CHECK (interval_s BETWEEN 30 AND 600),
    enabled         INTEGER NOT NULL DEFAULT 1,
    version         INTEGER NOT NULL DEFAULT 1,
    created_at      TEXT    NOT NULL,
    updated_at      TEXT    NOT NULL
);

ALTER TABLE hosts ADD COLUMN package TEXT;
ALTER TABLE hosts ADD COLUMN package_chosen_by TEXT NOT NULL DEFAULT 'auto'
    CHECK (package_chosen_by IN ('auto', 'admin'));
ALTER TABLE hosts ADD COLUMN proxmox_cluster_id INTEGER REFERENCES proxmox_clusters (id) ON DELETE SET NULL;
ALTER TABLE hosts ADD COLUMN proxmox_id TEXT;      -- node/pve2, qemu/104, lxc/102
ALTER TABLE hosts ADD COLUMN proxmox_created INTEGER NOT NULL DEFAULT 0; -- 1: the reader made it
ALTER TABLE hosts ADD COLUMN proxmox_parent TEXT;  -- the node the reader put in depends_on
CREATE UNIQUE INDEX hosts_proxmox ON hosts (proxmox_cluster_id, proxmox_id) WHERE proxmox_id IS NOT NULL;

CREATE TABLE threshold_overrides (
    threshold_id INTEGER NOT NULL REFERENCES thresholds (id) ON DELETE CASCADE,
    host_id      INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    value        REAL,    -- NULL keeps the package's
    for_s        INTEGER CHECK (for_s IS NULL OR for_s >= 0),
    margin       REAL,
    severity     TEXT    CHECK (severity IS NULL OR severity IN ('critical', 'high', 'medium', 'info')),
    enabled      INTEGER NOT NULL DEFAULT 1,
    version      INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (threshold_id, host_id)
);
CREATE INDEX threshold_overrides_host ON threshold_overrides (host_id);

-- A pinned host chart names a package's chart, no longer one of six fixed ids.
CREATE TABLE pinned_charts_new (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title      TEXT    NOT NULL CHECK (length(title) BETWEEN 1 AND 100),
    kind       TEXT    NOT NULL CHECK (kind IN ('host', 'query')),
    host       TEXT,
    chart      TEXT    CHECK (chart IS NULL OR length(chart) BETWEEN 1 AND 40),
    expr       TEXT    CHECK (length(expr) <= 4000),
    unit       TEXT    CHECK (unit IN ('none', 'ratio', 'percent', 'bytes', 'bytes_per_second', 'seconds')),
    period     TEXT    NOT NULL CHECK (period IN ('1h', '6h', '24h', '7d', '30d', '1y', '5y')),
    position   INTEGER NOT NULL,
    version    INTEGER NOT NULL DEFAULT 1,
    created_at TEXT    NOT NULL,
    CHECK ((kind = 'host' AND host IS NOT NULL AND chart IS NOT NULL AND expr IS NULL AND unit IS NULL)
        OR (kind = 'query' AND expr IS NOT NULL AND unit IS NOT NULL AND host IS NULL AND chart IS NULL))
);
INSERT INTO pinned_charts_new SELECT * FROM pinned_charts;
DROP TABLE pinned_charts;
ALTER TABLE pinned_charts_new RENAME TO pinned_charts;
CREATE INDEX pinned_charts_user ON pinned_charts (user_id, position);
