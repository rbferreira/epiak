-- Spec 087: one-off happenings on a machine, reported by its agent (a reboot, an OOM kill) and, in
-- part 2, by the server (a port opened). They feed the events drawn on the host's charts and the
-- probable cause of its incidents. Capped per host and per hour in agentsrv, deleted with the
-- history retention.
CREATE TABLE host_events (
    id          INTEGER PRIMARY KEY,
    host_id     INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    at          TEXT    NOT NULL,
    kind        TEXT    NOT NULL,
    dedupe      TEXT    NOT NULL, -- the reporter's key: an event sent twice is stored once
    detail      TEXT    NOT NULL DEFAULT '{}', -- JSON object of short strings
    recorded_at TEXT    NOT NULL,
    UNIQUE (host_id, dedupe)
);
CREATE INDEX host_events_by_host ON host_events (host_id, at);
