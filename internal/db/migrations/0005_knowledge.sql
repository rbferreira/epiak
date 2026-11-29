-- Spec 009: the knowledge base of ADR-0015. data-model.md of specs/009-knowledge-base.

-- Incidents shorter than this, nobody took and no action ran on, write no draft (research R10).
ALTER TABLE settings ADD COLUMN knowledge_draft_threshold_s INTEGER NOT NULL DEFAULT 300;

CREATE TABLE knowledge_entries (
    id           INTEGER PRIMARY KEY AUTOINCREMENT, -- never reused
    type         TEXT    NOT NULL CHECK (type IN ('resolution', 'runbook', 'known_issue', 'postmortem', 'note')),
    title        TEXT    NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    body         TEXT    NOT NULL DEFAULT '' CHECK (length(body) <= 20000),
    fields       TEXT    NOT NULL DEFAULT '{}', -- the type's own fields, JSON
    fields_text  TEXT    NOT NULL DEFAULT '',   -- their text joined, for the index
    until        TEXT,                          -- a known issue's end date, YYYY-MM-DD
    status       TEXT    NOT NULL CHECK (status IN ('draft', 'confirmed', 'archived')),
    origin       TEXT    NOT NULL CHECK (origin IN ('person', 'mechanical', 'ai')),
    model        TEXT    NOT NULL DEFAULT '' CHECK (length(model) <= 200),
    root         TEXT    NOT NULL DEFAULT '',   -- a queue draft's object; '' otherwise
    created_by   TEXT    NOT NULL,
    created_at   TEXT    NOT NULL,
    confirmed_by TEXT,
    confirmed_at TEXT,
    updated_by   TEXT,                          -- null until a person edits it
    updated_at   TEXT    NOT NULL,
    version      INTEGER NOT NULL DEFAULT 1,
    CHECK ((origin = 'ai') = (model <> ''))
);
-- At most one pending queue draft per object (ADR-0015, grouping).
CREATE UNIQUE INDEX knowledge_pending_root ON knowledge_entries (root) WHERE status = 'draft' AND root <> '';
CREATE INDEX knowledge_entries_status ON knowledge_entries (status, created_at);

CREATE TABLE knowledge_subjects (
    entry_id INTEGER NOT NULL REFERENCES knowledge_entries (id) ON DELETE CASCADE,
    subject  TEXT    NOT NULL CHECK (length(subject) BETWEEN 3 AND 300),
    PRIMARY KEY (entry_id, subject)
);
CREATE INDEX knowledge_subjects_subject ON knowledge_subjects (subject, entry_id);

-- No foreign key on incident_id: knowledge outlives the incidents it came from.
CREATE TABLE knowledge_incidents (
    entry_id    INTEGER NOT NULL REFERENCES knowledge_entries (id) ON DELETE CASCADE,
    incident_id INTEGER NOT NULL,
    PRIMARY KEY (entry_id, incident_id)
);
CREATE INDEX knowledge_incidents_incident ON knowledge_incidents (incident_id);

CREATE VIRTUAL TABLE knowledge_fts USING fts5 (
    title, body, fields_text,
    content = 'knowledge_entries', content_rowid = 'id',
    tokenize = 'unicode61 remove_diacritics 2'
);
CREATE TRIGGER knowledge_fts_insert AFTER INSERT ON knowledge_entries BEGIN
    INSERT INTO knowledge_fts (rowid, title, body, fields_text) VALUES (new.id, new.title, new.body, new.fields_text);
END;
CREATE TRIGGER knowledge_fts_delete AFTER DELETE ON knowledge_entries BEGIN
    INSERT INTO knowledge_fts (knowledge_fts, rowid, title, body, fields_text) VALUES ('delete', old.id, old.title, old.body, old.fields_text);
END;
CREATE TRIGGER knowledge_fts_update AFTER UPDATE OF title, body, fields_text ON knowledge_entries BEGIN
    INSERT INTO knowledge_fts (knowledge_fts, rowid, title, body, fields_text) VALUES ('delete', old.id, old.title, old.body, old.fields_text);
    INSERT INTO knowledge_fts (rowid, title, body, fields_text) VALUES (new.id, new.title, new.body, new.fields_text);
END;

-- The drafter's position in the resolved incidents (research R3). It starts at the upgrade, so the
-- incidents of the past do not flood the queue. The index keeps its poll to a lookup.
CREATE INDEX incidents_resolved ON incidents (resolved_at, id) WHERE resolved_at IS NOT NULL;
CREATE TABLE knowledge_cursor (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    resolved_at TEXT    NOT NULL,
    incident_id INTEGER NOT NULL
);
INSERT INTO knowledge_cursor (id, resolved_at, incident_id)
    VALUES (1, strftime('%Y-%m-%dT%H:%M:%S.000000000Z', 'now'), (SELECT IFNULL(MAX(id), 0) FROM incidents));
