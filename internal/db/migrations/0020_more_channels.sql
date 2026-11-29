-- Spec 037: a channel may also be email, ntfy, discord or slack. SQLite cannot change a CHECK
-- constraint, so channels is rebuilt. Two tables refer to it with ON DELETE CASCADE, and dropping
-- the parent with them in place would delete their rows, so they are copied aside, dropped, and
-- rebuilt after it, with the same rows.
CREATE TABLE deliveries_keep AS SELECT * FROM deliveries;
CREATE TABLE incident_messages_keep AS SELECT * FROM incident_messages;
DROP TABLE deliveries;
DROP TABLE incident_messages;

CREATE TABLE channels_new (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL UNIQUE,
    kind       TEXT    NOT NULL CHECK (kind IN ('telegram', 'webhook', 'email', 'ntfy', 'discord', 'slack')),
    language   TEXT    NOT NULL CHECK (language IN ('en', 'pt-BR')),
    params     TEXT    NOT NULL DEFAULT '{}',
    secret     BLOB    NOT NULL,
    templates  TEXT    NOT NULL DEFAULT '{}',
    enabled    INTEGER NOT NULL DEFAULT 1,
    version    INTEGER NOT NULL DEFAULT 1,
    created_at TEXT    NOT NULL,
    updated_at TEXT    NOT NULL
);
INSERT INTO channels_new (id, name, kind, language, params, secret, templates, enabled, version, created_at, updated_at)
    SELECT id, name, kind, language, params, secret, templates, enabled, version, created_at, updated_at FROM channels;
DROP TABLE channels;
ALTER TABLE channels_new RENAME TO channels;

CREATE TABLE deliveries (
    id          INTEGER PRIMARY KEY,
    channel_id  INTEGER NOT NULL REFERENCES channels (id) ON DELETE CASCADE,
    incident_id INTEGER REFERENCES incidents (id) ON DELETE SET NULL,
    event       TEXT    NOT NULL,
    payload     TEXT    NOT NULL,
    state       TEXT    NOT NULL CHECK (state IN ('pending', 'sent', 'failed')),
    attempts    INTEGER NOT NULL DEFAULT 0,
    next_at     TEXT    NOT NULL,
    last_error  TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL,
    sent_at     TEXT
);
CREATE INDEX deliveries_pending ON deliveries (channel_id, state, id);
INSERT INTO deliveries (id, channel_id, incident_id, event, payload, state, attempts, next_at, last_error, created_at, sent_at)
    SELECT id, channel_id, incident_id, event, payload, state, attempts, next_at, last_error, created_at, sent_at FROM deliveries_keep;

CREATE TABLE incident_messages (
    incident_id INTEGER NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    channel_id  INTEGER NOT NULL REFERENCES channels (id) ON DELETE CASCADE,
    message_id  INTEGER NOT NULL,
    PRIMARY KEY (incident_id, channel_id)
);
INSERT INTO incident_messages (incident_id, channel_id, message_id)
    SELECT incident_id, channel_id, message_id FROM incident_messages_keep;

DROP TABLE deliveries_keep;
DROP TABLE incident_messages_keep;
