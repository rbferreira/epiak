-- Spec 044: the health report on a schedule and the weekly check-up.
--
-- One row of settings for both (id = 1, off by default). The channels are chosen by id with no
-- foreign key: rebuilding the channels table (as spec 037 did) must never silently change a
-- setting, and a channel that is gone is read as "no channel".
CREATE TABLE health_report_settings (
    id                 INTEGER PRIMARY KEY CHECK (id = 1),
    report_enabled     INTEGER NOT NULL DEFAULT 0,
    report_period      TEXT    NOT NULL DEFAULT 'weekly' CHECK (report_period IN ('daily', 'weekly', 'monthly')),
    report_time        TEXT    NOT NULL DEFAULT '08:00', -- HH:MM in Epiak's time zone
    report_weekday     INTEGER NOT NULL DEFAULT 1 CHECK (report_weekday BETWEEN 0 AND 6), -- Sunday = 0
    report_month_day   INTEGER NOT NULL DEFAULT 1 CHECK (report_month_day BETWEEN 1 AND 28),
    report_channel_id  INTEGER,
    exclude_hosts      TEXT    NOT NULL DEFAULT '[]', -- JSON array of host names
    exclude_labels     TEXT    NOT NULL DEFAULT '[]', -- JSON array of "key=value"
    include_checkup    INTEGER NOT NULL DEFAULT 1,
    checkup_enabled    INTEGER NOT NULL DEFAULT 0,
    checkup_time       TEXT    NOT NULL DEFAULT '08:00',
    checkup_channel_id INTEGER,
    report_last_slot   TEXT,  -- the latest slot built, so a restart never repeats it
    checkup_last_slot  TEXT,
    version            INTEGER NOT NULL DEFAULT 1,
    updated_at         TEXT,
    updated_by         TEXT    NOT NULL DEFAULT ''
);
INSERT INTO health_report_settings (id) VALUES (1);

-- The kept pages. content is the structured report (JSON); the page and the message are both
-- rendered from it. summary is the model's text, when the feature was on.
CREATE TABLE health_reports (
    id            INTEGER PRIMARY KEY,
    kind          TEXT    NOT NULL CHECK (kind IN ('report', 'checkup')),
    period_from   TEXT    NOT NULL,
    period_to     TEXT    NOT NULL,
    created_at    TEXT    NOT NULL,
    manual        INTEGER NOT NULL DEFAULT 0,
    content       TEXT    NOT NULL,
    summary       TEXT    NOT NULL DEFAULT '',
    summary_model TEXT    NOT NULL DEFAULT '',
    sent_to       TEXT    NOT NULL DEFAULT '' -- the channel it was queued to, '' when kept as a page only
);
CREATE INDEX health_reports_created ON health_reports (kind, created_at DESC);

-- The fourth AI feature (spec 044). SQLite cannot change a CHECK constraint, so the table is rebuilt
-- with the same rows; nothing refers to it.
CREATE TABLE ai_features_new (
    feature     TEXT    PRIMARY KEY CHECK (feature IN ('probable_cause', 'incident_summary', 'draft_rewrite', 'health_summary')),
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
INSERT INTO ai_features (feature) VALUES ('health_summary');
