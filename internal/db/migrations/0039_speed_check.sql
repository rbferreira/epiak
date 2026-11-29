-- Spec 075: the speed check. checks: allow type 'speed' and intervals up to a day. SQLite cannot
-- change a CHECK constraint, so the table is rebuilt as 0003_agent.sql did. No table refers to
-- checks, so dropping the old one cascades nowhere. Column order is that of the table now
-- (recover_s was added last, by 0010), because the copy is SELECT *.
CREATE TABLE checks_new (
    id            INTEGER PRIMARY KEY,
    host_id       INTEGER REFERENCES hosts (id) ON DELETE CASCADE,
    name          TEXT    NOT NULL,
    type          TEXT    NOT NULL CHECK (type IN ('ping', 'tcp', 'dns', 'http', 'tls', 'local', 'speed')),
    params        TEXT    NOT NULL DEFAULT '{}',
    secret        BLOB,
    interval_s    INTEGER NOT NULL DEFAULT 30 CHECK (interval_s BETWEEN 10 AND 86400),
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
    updated_at    TEXT    NOT NULL,
    recover_s     INTEGER NOT NULL DEFAULT 0 CHECK (recover_s BETWEEN 0 AND 3600)
);
INSERT INTO checks_new SELECT * FROM checks;
DROP TABLE checks;
ALTER TABLE checks_new RENAME TO checks;
CREATE UNIQUE INDEX checks_name ON checks (IFNULL(host_id, 0), name);
