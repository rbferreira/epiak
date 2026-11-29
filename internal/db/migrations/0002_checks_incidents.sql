-- Spec 002: hosts, checks, thresholds, maintenance, channels (configuration) and incidents,
-- deliveries (history). data-model.md of specs/002-checks-incidents.

CREATE TABLE hosts (
    id            INTEGER PRIMARY KEY,
    name          TEXT    NOT NULL UNIQUE,
    address       TEXT    NOT NULL,
    labels        TEXT    NOT NULL DEFAULT '{}',
    depends_on    TEXT    NOT NULL DEFAULT '[]',
    host_check_id INTEGER, -- one of its checks; no foreign key, to avoid a cycle between the tables
    version       INTEGER NOT NULL DEFAULT 1,
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL
);

CREATE TABLE checks (
    id            INTEGER PRIMARY KEY,
    host_id       INTEGER REFERENCES hosts (id) ON DELETE CASCADE,
    name          TEXT    NOT NULL,
    type          TEXT    NOT NULL CHECK (type IN ('ping', 'tcp', 'dns', 'http', 'tls')),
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
CREATE UNIQUE INDEX checks_name ON checks (IFNULL(host_id, 0), name);

ALTER TABLE targets ADD COLUMN host_id INTEGER REFERENCES hosts (id) ON DELETE SET NULL;
ALTER TABLE targets ADD COLUMN confirm_s INTEGER NOT NULL DEFAULT 60;

CREATE TABLE thresholds (
    id               INTEGER PRIMARY KEY,
    package          TEXT    NOT NULL,
    name             TEXT    NOT NULL,
    expr             TEXT    NOT NULL,
    op               TEXT    NOT NULL CHECK (op IN ('>', '<')),
    unit             TEXT    NOT NULL DEFAULT '',
    value            REAL    NOT NULL,
    for_s            INTEGER NOT NULL,
    margin           REAL,
    severity         TEXT    NOT NULL CHECK (severity IN ('critical', 'high', 'medium', 'info')),
    default_value    REAL    NOT NULL,
    default_for_s    INTEGER NOT NULL,
    default_severity TEXT    NOT NULL,
    enabled          INTEGER NOT NULL DEFAULT 1,
    version          INTEGER NOT NULL DEFAULT 1,
    UNIQUE (package, name)
);

CREATE TABLE maintenance (
    id          INTEGER PRIMARY KEY,
    object      TEXT    NOT NULL,
    kind        TEXT    NOT NULL CHECK (kind IN ('switch', 'once', 'weekly', 'monthly', 'cron')),
    starts_at   TEXT,
    ends_at     TEXT,
    weekdays    INTEGER NOT NULL DEFAULT 0, -- weekly: bit mask, Sunday = bit 0
    month_day   INTEGER,                    -- monthly: day of the month, 1-31 (the last day when shorter)
    month_week  INTEGER,                    -- monthly: Nth weekday, 1-4, or 5 for the last
    month_wday  TEXT,                       -- monthly: sun..sat, with month_week
    cron        TEXT,                       -- cron: five fields, in the configured time zone
    local_start TEXT,                       -- recurring: HH:MM in the configured time zone
    duration_s  INTEGER,                    -- recurring
    note        TEXT    NOT NULL DEFAULT '',
    created_by  TEXT    NOT NULL,
    version     INTEGER NOT NULL DEFAULT 1,
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL
);
CREATE INDEX maintenance_object ON maintenance (object);

CREATE TABLE channels (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL UNIQUE,
    kind       TEXT    NOT NULL CHECK (kind IN ('telegram', 'webhook')),
    language   TEXT    NOT NULL CHECK (language IN ('en', 'pt-BR')),
    params     TEXT    NOT NULL DEFAULT '{}',
    secret     BLOB    NOT NULL,
    templates  TEXT    NOT NULL DEFAULT '{}',
    enabled    INTEGER NOT NULL DEFAULT 1,
    version    INTEGER NOT NULL DEFAULT 1,
    created_at TEXT    NOT NULL,
    updated_at TEXT    NOT NULL
);

ALTER TABLE settings ADD COLUMN public_url TEXT NOT NULL DEFAULT '';
ALTER TABLE settings ADD COLUMN timezone TEXT NOT NULL DEFAULT '';
ALTER TABLE settings ADD COLUMN check_retry_s INTEGER NOT NULL DEFAULT 10;
ALTER TABLE settings ADD COLUMN flap_changes INTEGER NOT NULL DEFAULT 4;
ALTER TABLE settings ADD COLUMN flap_window_s INTEGER NOT NULL DEFAULT 1800;
ALTER TABLE settings ADD COLUMN flap_quiet_s INTEGER NOT NULL DEFAULT 1800;
ALTER TABLE settings ADD COLUMN reminder_critical_s INTEGER NOT NULL DEFAULT 1800;
ALTER TABLE settings ADD COLUMN reminder_high_s INTEGER NOT NULL DEFAULT 7200;
ALTER TABLE settings ADD COLUMN blip_count INTEGER NOT NULL DEFAULT 15;
ALTER TABLE settings ADD COLUMN blip_window_s INTEGER NOT NULL DEFAULT 1800;
ALTER TABLE settings ADD COLUMN blip_severity TEXT NOT NULL DEFAULT 'medium';

-- History.

CREATE TABLE incidents (
    id               INTEGER PRIMARY KEY,
    root             TEXT    NOT NULL,
    root_name        TEXT    NOT NULL,
    severity         TEXT    NOT NULL,
    state            TEXT    NOT NULL CHECK (state IN ('open', 'unstable', 'resolved')),
    reason           TEXT    NOT NULL DEFAULT '',
    maintenance      INTEGER NOT NULL DEFAULT 0,
    notified         INTEGER NOT NULL DEFAULT 0,
    acknowledged_by  TEXT,
    acknowledged_at  TEXT,
    opened_at        TEXT    NOT NULL,
    resolved_at      TEXT,
    resolution       TEXT,
    merged_into      INTEGER,
    last_reminder_at TEXT,
    changes          INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX incidents_state ON incidents (state);
CREATE INDEX incidents_root ON incidents (root);
CREATE INDEX incidents_opened ON incidents (opened_at);

CREATE TABLE incident_impacts (
    incident_id  INTEGER NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    object       TEXT    NOT NULL,
    name         TEXT    NOT NULL,
    since        TEXT    NOT NULL,
    recovered_at TEXT,
    PRIMARY KEY (incident_id, object)
);
CREATE INDEX incident_impacts_object ON incident_impacts (object);

CREATE TABLE incident_events (
    id          INTEGER PRIMARY KEY,
    incident_id INTEGER NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    at          TEXT    NOT NULL,
    kind        TEXT    NOT NULL,
    actor       TEXT    NOT NULL DEFAULT '',
    detail      TEXT    NOT NULL DEFAULT '{}'
);
CREATE INDEX incident_events_incident ON incident_events (incident_id);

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

CREATE TABLE incident_messages (
    incident_id INTEGER NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    channel_id  INTEGER NOT NULL REFERENCES channels (id) ON DELETE CASCADE,
    message_id  INTEGER NOT NULL,
    PRIMARY KEY (incident_id, channel_id)
);
