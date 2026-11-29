-- Spec 003: the agent CA, enrollment tokens, agents and their actions (configuration and state),
-- local checks as checks of type 'local', and the history of action runs, gaps and updates.
-- data-model.md of specs/003-linux-agent.

CREATE TABLE agent_ca (
    id               INTEGER PRIMARY KEY CHECK (id = 1),
    cert             TEXT    NOT NULL,
    key              BLOB    NOT NULL, -- sealed
    server_cert      TEXT    NOT NULL, -- for agents.epiak.invalid (research R4)
    server_key       BLOB    NOT NULL, -- sealed
    server_not_after TEXT    NOT NULL,
    created_at       TEXT    NOT NULL
);

CREATE TABLE enrollment_tokens (
    hash       TEXT    PRIMARY KEY, -- SHA-256 of the token, hex; the token itself is never stored
    host_id    INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    created_by TEXT    NOT NULL,
    created_at TEXT    NOT NULL,
    expires_at TEXT    NOT NULL,
    used_at    TEXT
);
CREATE INDEX enrollment_tokens_host ON enrollment_tokens (host_id);

CREATE TABLE agents (
    host_id        INTEGER PRIMARY KEY REFERENCES hosts (id) ON DELETE CASCADE, -- deleting the host revokes the agent
    cert_serial    TEXT    NOT NULL UNIQUE, -- the only certificate accepted for the host
    cert_not_after TEXT    NOT NULL,
    version        TEXT    NOT NULL DEFAULT '',
    arch           TEXT    NOT NULL CHECK (arch IN ('amd64', 'arm64')),
    enrolled_at    TEXT    NOT NULL,
    last_seen_at   TEXT,
    clock_skew_ms  INTEGER NOT NULL DEFAULT 0,
    files          TEXT    NOT NULL DEFAULT '[]',
    buffer_state   TEXT    NOT NULL DEFAULT 'ok' CHECK (buffer_state IN ('ok', 'buffering', 'unavailable')),
    update_state   TEXT
);

CREATE TABLE agent_actions (
    host_id   INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    name      TEXT    NOT NULL,
    timeout_s INTEGER NOT NULL DEFAULT 60 CHECK (timeout_s BETWEEN 1 AND 3600),
    file      TEXT    NOT NULL,
    PRIMARY KEY (host_id, name)
);

-- checks: allow type 'local'. SQLite cannot change a CHECK constraint, so the table is rebuilt.
-- No table refers to checks, so dropping the old one cascades nowhere.
CREATE TABLE checks_new (
    id            INTEGER PRIMARY KEY,
    host_id       INTEGER REFERENCES hosts (id) ON DELETE CASCADE,
    name          TEXT    NOT NULL,
    type          TEXT    NOT NULL CHECK (type IN ('ping', 'tcp', 'dns', 'http', 'tls', 'local')),
    params        TEXT    NOT NULL DEFAULT '{}',
    secret        BLOB,
    interval_s    INTEGER NOT NULL DEFAULT 30 CHECK (interval_s BETWEEN 10 AND 3600),
    timeout_s     INTEGER NOT NULL DEFAULT 10 CHECK (timeout_s >= 1 AND timeout_s <= interval_s),
    confirm_s     INTEGER NOT NULL DEFAULT 60 CHECK (confirm_s BETWEEN 0 AND 3600),
    severity      TEXT    NOT NULL CHECK (severity IN ('critical', 'high', 'medium', 'info')),
    flapping      INTEGER NOT NULL DEFAULT 1,
    micro_outages INTEGER NOT NULL DEFAULT 1,
    reminders     INTEGER NOT NULL DEFAULT 1,
    depends_on    TEXT    NOT NULL DEFAULT '[]',
    enabled       INTEGER NOT NULL DEFAULT 1,
    version       INTEGER NOT NULL DEFAULT 1,
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL
);
INSERT INTO checks_new SELECT * FROM checks;
DROP TABLE checks;
ALTER TABLE checks_new RENAME TO checks;
CREATE UNIQUE INDEX checks_name ON checks (IFNULL(host_id, 0), name);

ALTER TABLE settings ADD COLUMN agent_auto_update INTEGER NOT NULL DEFAULT 0;

-- History. Rows name the host rather than refer to it: history outlives the host and moves
-- between installations with a restore, where host ids differ.

CREATE TABLE action_runs (
    id           INTEGER PRIMARY KEY,
    host         TEXT    NOT NULL,
    action       TEXT    NOT NULL,
    requested_by TEXT    NOT NULL,
    requested_at TEXT    NOT NULL,
    finished_at  TEXT,
    state        TEXT    NOT NULL CHECK (state IN ('sent', 'running', 'done', 'timed_out', 'refused', 'agent_offline')),
    exit_code    INTEGER,
    output       TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX action_runs_host ON action_runs (host, id);

CREATE TABLE agent_gaps (
    id          INTEGER PRIMARY KEY,
    host        TEXT    NOT NULL,
    from_at     TEXT    NOT NULL, -- first sample time dropped
    to_at       TEXT    NOT NULL, -- last sample time dropped
    samples     INTEGER NOT NULL,
    reported_at TEXT    NOT NULL
);
CREATE INDEX agent_gaps_host ON agent_gaps (host, id);

CREATE TABLE agent_updates (
    id           INTEGER PRIMARY KEY,
    host         TEXT    NOT NULL,
    from_version TEXT    NOT NULL,
    to_version   TEXT    NOT NULL,
    wave         INTEGER NOT NULL DEFAULT 0, -- 0 for a manual update, 1 or 2 for automatic waves
    plan         INTEGER,                    -- the waves of one request share it
    state        TEXT    NOT NULL CHECK (state IN ('pending', 'done', 'failed', 'rolled_back')),
    started_at   TEXT,                       -- null while waiting for its wave
    finished_at  TEXT,
    error        TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX agent_updates_host ON agent_updates (host, id);
