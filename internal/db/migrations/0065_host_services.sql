-- Spec 118: a host's services, as its agent last reported them, and the ones a person left out of
-- monitoring. Both are kept by the host's id, so they follow a rename and go with the host.

-- The last report of a host, replacing the one before.
CREATE TABLE host_services (
    host_id     INTEGER PRIMARY KEY REFERENCES hosts (id) ON DELETE CASCADE,
    report      TEXT    NOT NULL, -- the cleaned report, JSON
    received_at TEXT    NOT NULL
);

-- The services a person left out: unit_failed and task_failed do not watch them. Kept apart from
-- the report, so the choice stays while the unit is missing from it and applies when it is back.
CREATE TABLE host_unwatched_services (
    host_id      INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    unit         TEXT    NOT NULL,
    unwatched_by TEXT    NOT NULL,
    unwatched_at TEXT    NOT NULL,
    PRIMARY KEY (host_id, unit)
);
