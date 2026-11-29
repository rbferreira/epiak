-- Spec 060: notification routing rules, on-call schedules, and the recipients an incident keeps.
-- Channels and schedules are referenced by id inside the JSON columns, so a rename costs nothing.

CREATE TABLE oncall_schedules (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL UNIQUE,
    timezone   TEXT    NOT NULL,
    weekday    INTEGER NOT NULL CHECK (weekday BETWEEN 0 AND 6),
    handover   TEXT    NOT NULL, -- HH:MM in the schedule's zone
    starts_on  TEXT    NOT NULL, -- YYYY-MM-DD: the rotation counts weeks from the first hand-over on or after it
    members    TEXT    NOT NULL DEFAULT '[]', -- [{"user": "", "channels": [id, ...]}]
    created_at TEXT    NOT NULL,
    updated_at TEXT    NOT NULL
);

CREATE TABLE routing_rules (
    id         INTEGER PRIMARY KEY,
    position   INTEGER NOT NULL,
    severities TEXT    NOT NULL DEFAULT '[]',
    labels     TEXT    NOT NULL DEFAULT '{}',
    channels   TEXT    NOT NULL DEFAULT '[]', -- channel ids
    schedules  TEXT    NOT NULL DEFAULT '[]'  -- schedule ids
);

-- The channels an incident was routed to when it first notified; everyone = 1 means every enabled
-- channel, whenever the message is queued (today's behaviour).
CREATE TABLE incident_routes (
    incident_id INTEGER PRIMARY KEY REFERENCES incidents (id) ON DELETE CASCADE,
    everyone    INTEGER NOT NULL DEFAULT 1,
    channels    TEXT    NOT NULL DEFAULT '[]'
);
-- Incidents notified before this migration keep reaching every channel.
INSERT INTO incident_routes (incident_id, everyone, channels)
    SELECT DISTINCT incident_id, 1, '[]' FROM deliveries
    WHERE incident_id IS NOT NULL AND incident_id IN (SELECT id FROM incidents);
