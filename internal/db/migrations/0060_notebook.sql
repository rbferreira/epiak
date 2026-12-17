-- Spec 115, ADR-0024: Epibot's notebook, what it believes about this installation, and the nights
-- that wrote it. History, like the incidents its notes cite: a backup without history leaves it out,
-- and a restore without history keeps the notebook with the history it came from. Times are UTC
-- RFC 3339 text; days are dates (YYYY-MM-DD) in the installation's zone.
CREATE TABLE agent_notes (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    subject      TEXT    NOT NULL,                 -- host:…, check:…, label:key=value or installation
    text         TEXT    NOT NULL,                 -- one line, at most 300 characters
    kind         TEXT    NOT NULL CHECK (kind IN ('fact', 'pattern')),
    state        TEXT    NOT NULL DEFAULT 'tentative' CHECK (state IN ('tentative', 'settled', 'archived')),
    written_by   TEXT    NOT NULL CHECK (written_by IN ('agent', 'person')),
    pinned       INTEGER NOT NULL DEFAULT 0,
    confirmed_by TEXT,
    confirmed_at TEXT,
    person_at    TEXT,                             -- when a person last wrote, edited, confirmed or pinned it: undo leaves it
    seen         INTEGER NOT NULL DEFAULT 0,       -- distinct days of its sources, computed
    first_seen   TEXT,
    last_seen    TEXT,
    every_s      INTEGER NOT NULL DEFAULT 0,       -- a pattern's period; 0: none
    archived_at  TEXT,
    why_archived TEXT,                             -- a code
    created_at   TEXT    NOT NULL,
    updated_at   TEXT    NOT NULL,
    version      INTEGER NOT NULL DEFAULT 1
);

CREATE INDEX agent_notes_subject ON agent_notes (subject);

CREATE TABLE agent_note_sources (
    note_id INTEGER NOT NULL REFERENCES agent_notes (id) ON DELETE CASCADE,
    kind    TEXT    NOT NULL CHECK (kind IN ('incident', 'check', 'host', 'knowledge')),
    ref     TEXT    NOT NULL,
    day     TEXT    NOT NULL,
    PRIMARY KEY (note_id, kind, ref, day)
);

-- One row per night, written once when it ends. before is the notebook as it was (JSON), so the
-- night can be undone; only the last 30 nights keep it.
CREATE TABLE agent_nights (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    kind       TEXT    NOT NULL CHECK (kind IN ('night', 'general', 'now')),
    due_at     TEXT,
    started_at TEXT,
    ended_at   TEXT,
    state      TEXT    NOT NULL CHECK (state IN ('running', 'done', 'partial', 'failed', 'missed', 'undone')),
    why        TEXT,                               -- a code
    tokens     INTEGER NOT NULL DEFAULT 0,
    counts     TEXT    NOT NULL DEFAULT '{}',      -- {"added", "joined", "corrected", "archived", "refused"}
    before     TEXT,
    undone_by  TEXT,
    undone_at  TEXT
);

-- The learning mode's settings, one row: configuration, unlike the notebook. since is when it was
-- last turned on; no night is owed from before it.
CREATE TABLE agent_learning (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    enabled    INTEGER NOT NULL DEFAULT 0,
    hour       INTEGER NOT NULL DEFAULT 3  CHECK (hour BETWEEN 0 AND 23),
    weekday    INTEGER NOT NULL DEFAULT 0  CHECK (weekday BETWEEN 0 AND 6), -- of the general study; 0 is Sunday
    max_tokens INTEGER NOT NULL DEFAULT 200000,
    guidance   TEXT    NOT NULL DEFAULT '',
    since      TEXT,
    version    INTEGER NOT NULL DEFAULT 1,
    updated_at TEXT,
    updated_by TEXT
);
INSERT INTO agent_learning (id) VALUES (1);
