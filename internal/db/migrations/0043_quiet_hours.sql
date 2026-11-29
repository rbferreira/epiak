-- Spec 080: quiet hours. A delivery held by its channel's quiet hours waits in the state 'held', and
-- becomes 'digested' when the digest that carries it is queued. SQLite cannot change a CHECK
-- constraint, so deliveries is rebuilt; nothing refers to it.
CREATE TABLE deliveries_new (
    id          INTEGER PRIMARY KEY,
    channel_id  INTEGER NOT NULL REFERENCES channels (id) ON DELETE CASCADE,
    incident_id INTEGER REFERENCES incidents (id) ON DELETE SET NULL,
    event       TEXT    NOT NULL,
    payload     TEXT    NOT NULL,
    state       TEXT    NOT NULL CHECK (state IN ('pending', 'sent', 'failed', 'held', 'digested')),
    attempts    INTEGER NOT NULL DEFAULT 0,
    next_at     TEXT    NOT NULL,
    last_error  TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL,
    sent_at     TEXT
);
INSERT INTO deliveries_new (id, channel_id, incident_id, event, payload, state, attempts, next_at, last_error, created_at, sent_at)
    SELECT id, channel_id, incident_id, event, payload, state, attempts, next_at, last_error, created_at, sent_at FROM deliveries;
DROP TABLE deliveries;
ALTER TABLE deliveries_new RENAME TO deliveries;
CREATE INDEX deliveries_pending ON deliveries (channel_id, state, id);
