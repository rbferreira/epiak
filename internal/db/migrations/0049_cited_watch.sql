-- Spec 090. The model's cause as a structured answer whose claims cite facts of the context
-- document: summary, confidence, claims with the facts' own words, how many were left out. The
-- plain model_text stays, holding the cleaned summary, for messages and the document.
ALTER TABLE incident_causes ADD COLUMN model_answer TEXT;

-- One rating per author: the rules' candidates and the model's answer are rated apart, so the
-- rules' hit rate keeps moving when a model is on. Earlier ratings went to what was shown: the
-- model's text when there was one ("source" is its name), the rules' otherwise.
CREATE TABLE cause_ratings_new (
    incident_id INTEGER NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    of          TEXT    NOT NULL CHECK (of IN ('rules', 'model')),
    verdict     TEXT    NOT NULL CHECK (verdict IN ('up', 'down')),
    source      TEXT    NOT NULL,
    rated_by    TEXT    NOT NULL,
    rated_at    TEXT    NOT NULL,
    PRIMARY KEY (incident_id, of)
);
INSERT INTO cause_ratings_new (incident_id, of, verdict, source, rated_by, rated_at)
    SELECT incident_id, CASE WHEN source = 'rules' THEN 'rules' ELSE 'model' END, verdict, source, rated_by, rated_at
    FROM cause_ratings;
DROP TABLE cause_ratings;
ALTER TABLE cause_ratings_new RENAME TO cause_ratings;

-- A condition watched, without the model, to tell whether a fix held. It records; the engine
-- closes incidents by its own rules (ADR-0005). kind is checked in Go, so a new kind needs no
-- table change.
CREATE TABLE incident_watches (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    incident_id  INTEGER NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    kind         TEXT    NOT NULL,
    target       TEXT    NOT NULL,
    value        REAL,
    minutes      INTEGER,
    times        INTEGER,
    source       TEXT    NOT NULL CHECK (source IN ('rule', 'person', 'model')),
    model        TEXT,
    state        TEXT    NOT NULL CHECK (state IN ('proposed', 'watching', 'held', 'broken', 'expired', 'stopped')),
    note         TEXT,
    started_by   TEXT,
    started_at   TEXT    NOT NULL,
    held_s       INTEGER NOT NULL DEFAULT 0,
    passes       INTEGER NOT NULL DEFAULT 0,
    last_data_at TEXT,
    last_value   REAL,
    ended_at     TEXT
);
CREATE INDEX incident_watches_incident ON incident_watches (incident_id);
CREATE UNIQUE INDEX incident_watches_one_watching ON incident_watches (incident_id) WHERE state = 'watching';
CREATE UNIQUE INDEX incident_watches_one_proposed ON incident_watches (incident_id) WHERE state = 'proposed';
