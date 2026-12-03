-- Spec 104 (proof of concept): the AI goes into the host over SSH.

-- The feature's switch, model and default sit in ai_features like the other model features
-- (ADR-0016), off until an administrator turns it on (FR-001). The table is rebuilt for its CHECK
-- (the spec 072 pattern).
CREATE TABLE ai_features_new (
    feature     TEXT    PRIMARY KEY CHECK (feature IN ('probable_cause', 'incident_summary', 'draft_rewrite', 'health_summary',
                                                       'promql_assist', 'host_investigation')),
    enabled     INTEGER NOT NULL DEFAULT 0,
    model       TEXT    NOT NULL DEFAULT '',
    raw_metrics INTEGER NOT NULL DEFAULT 0,
    version     INTEGER NOT NULL DEFAULT 1,
    updated_at  TEXT,
    updated_by  TEXT    NOT NULL DEFAULT ''
);
INSERT INTO ai_features_new SELECT * FROM ai_features;
DROP TABLE ai_features;
ALTER TABLE ai_features_new RENAME TO ai_features;
INSERT INTO ai_features (feature) VALUES ('host_investigation');

-- An access: a user on the hosts and a key, and what the AI may do with it. The private key is
-- sealed (Principle VI) and never leaves this table but into the SSH client's memory.
CREATE TABLE host_accesses (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT    NOT NULL UNIQUE,
    username   TEXT    NOT NULL,
    port       INTEGER NOT NULL,
    mode       TEXT    NOT NULL CHECK (mode IN ('diagnose', 'repair_ask', 'repair_auto')),
    key_sealed BLOB    NOT NULL,
    public_key TEXT    NOT NULL,
    version    INTEGER NOT NULL DEFAULT 1,
    created_at TEXT    NOT NULL,
    created_by TEXT    NOT NULL,
    updated_at TEXT    NOT NULL,
    updated_by TEXT    NOT NULL
);

-- The hosts of an access, chosen one by one (a host belongs to one access at most), with the
-- host key an administrator approved and what the last Test found.
CREATE TABLE host_access_hosts (
    access_id     INTEGER NOT NULL REFERENCES host_accesses (id) ON DELETE CASCADE,
    host_id       INTEGER NOT NULL UNIQUE REFERENCES hosts (id) ON DELETE CASCADE,
    host_key      TEXT,
    host_key_type TEXT,
    approved_by   TEXT,
    approved_at   TEXT,
    tested_at     TEXT,
    test_user     TEXT,
    test_sudo     INTEGER,
    test_system   TEXT,
    PRIMARY KEY (access_id, host_id)
);

-- A session of the AI on a host for an incident: the diagnosis, then perhaps a repair.
CREATE TABLE investigations (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    incident_id INTEGER NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    host        TEXT    NOT NULL,
    access_id   INTEGER, -- no foreign key: history outlives the access (a restore may lack it)
    mode        TEXT    NOT NULL,
    trigger     TEXT    NOT NULL,
    state       TEXT    NOT NULL CHECK (state IN ('running', 'done', 'failed')),
    end_reason  TEXT,
    finding     TEXT,
    model       TEXT,
    tokens_in   INTEGER NOT NULL DEFAULT 0,
    tokens_out  INTEGER NOT NULL DEFAULT 0,
    rating      TEXT CHECK (rating IN ('up', 'down')),
    rated_by    TEXT,
    started_at  TEXT    NOT NULL,
    ended_at    TEXT
);
CREATE INDEX investigations_incident ON investigations (incident_id);
CREATE UNIQUE INDEX investigations_one_running ON investigations (incident_id) WHERE state = 'running';

-- Every command the model asked for, run or refused, with Epiak's classification. Outputs live
-- here, not in the audit log (FR-005).
CREATE TABLE investigation_steps (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    investigation_id INTEGER NOT NULL REFERENCES investigations (id) ON DELETE CASCADE,
    phase            TEXT    NOT NULL CHECK (phase IN ('diagnosis', 'repair')),
    command          TEXT    NOT NULL,
    reason           TEXT    NOT NULL,
    class            TEXT    NOT NULL,
    rule             TEXT    NOT NULL,
    ran              INTEGER NOT NULL,
    refusal          TEXT,
    exit_code        INTEGER,
    output           TEXT,
    cut_bytes        INTEGER NOT NULL DEFAULT 0,
    duration_ms      INTEGER NOT NULL DEFAULT 0,
    at               TEXT    NOT NULL
);
CREATE INDEX investigation_steps_session ON investigation_steps (investigation_id);

-- A repair the AI proposed: the commands in order, each classified by Epiak.
CREATE TABLE repair_proposals (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    investigation_id INTEGER NOT NULL UNIQUE REFERENCES investigations (id) ON DELETE CASCADE,
    incident_id      INTEGER NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    host             TEXT    NOT NULL,
    commands         TEXT    NOT NULL,
    expect           TEXT    NOT NULL,
    risk             TEXT    NOT NULL,
    state            TEXT    NOT NULL CHECK (state IN ('waiting', 'running', 'ran', 'failed', 'declined', 'expired', 'refused')),
    refusal          TEXT,
    automatic        INTEGER NOT NULL DEFAULT 0,
    decided_by       TEXT,
    decided_at       TEXT,
    decline_reason   TEXT,
    held             INTEGER,
    created_at       TEXT    NOT NULL,
    expires_at       TEXT    NOT NULL
);
CREATE INDEX repair_proposals_host ON repair_proposals (host, automatic, decided_at);
