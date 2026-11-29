-- Spec 010: AI assistance (data-model.md). The provider of ADR-0016 and its features, the record of
-- every model call, an incident's probable cause and its rating, the summarizer's position, and the
-- MCP switch.

CREATE TABLE ai_provider (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    kind       TEXT    NOT NULL CHECK (kind IN ('ollama', 'openai')),
    base_url   TEXT    NOT NULL,
    model      TEXT    NOT NULL DEFAULT '',
    key_sealed BLOB,
    version    INTEGER NOT NULL DEFAULT 1,
    updated_at TEXT    NOT NULL,
    updated_by TEXT    NOT NULL DEFAULT ''
);

CREATE TABLE ai_features (
    feature     TEXT    PRIMARY KEY CHECK (feature IN ('probable_cause', 'incident_summary', 'draft_rewrite')),
    enabled     INTEGER NOT NULL DEFAULT 0,
    model       TEXT    NOT NULL DEFAULT '',
    raw_metrics INTEGER NOT NULL DEFAULT 0,
    version     INTEGER NOT NULL DEFAULT 1,
    updated_at  TEXT,
    updated_by  TEXT    NOT NULL DEFAULT ''
);
INSERT INTO ai_features (feature) VALUES ('probable_cause'), ('incident_summary'), ('draft_rewrite');

-- One row per call, whatever its end; never the prompt or the answer (ADR-0016, What is kept).
CREATE TABLE ai_calls (
    id          INTEGER PRIMARY KEY,
    at          TEXT    NOT NULL,
    feature     TEXT    NOT NULL,
    model       TEXT    NOT NULL DEFAULT '',
    trigger     TEXT    NOT NULL,
    incident_id INTEGER,
    entry_id    INTEGER,
    tokens_in   INTEGER NOT NULL DEFAULT 0,
    tokens_out  INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    outcome     TEXT    NOT NULL CHECK (outcome IN ('done', 'failed', 'skipped')),
    reason      TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX ai_calls_at ON ai_calls (at);

-- Candidates are written once, when the incident opens, and never recomputed (FR-015).
CREATE TABLE incident_causes (
    incident_id INTEGER PRIMARY KEY REFERENCES incidents (id) ON DELETE CASCADE,
    found_at    TEXT    NOT NULL,
    candidates  TEXT    NOT NULL DEFAULT '[]',
    model_text  TEXT,
    model       TEXT,
    model_at    TEXT
);

CREATE TABLE cause_ratings (
    incident_id INTEGER PRIMARY KEY REFERENCES incidents (id) ON DELETE CASCADE,
    verdict     TEXT    NOT NULL CHECK (verdict IN ('up', 'down')),
    source      TEXT    NOT NULL,
    rated_by    TEXT    NOT NULL,
    rated_at    TEXT    NOT NULL
);

-- The summarizer's position in the resolved incidents, as knowledge_cursor is the drafter's. It is
-- moved to the newest resolved incident when the summary is switched on, so the past is never
-- summarized.
CREATE TABLE ai_summary_cursor (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    resolved_at TEXT    NOT NULL,
    incident_id INTEGER NOT NULL
);
INSERT INTO ai_summary_cursor (id, resolved_at, incident_id)
    VALUES (1, strftime('%Y-%m-%dT%H:%M:%S.000000000Z', 'now'), (SELECT IFNULL(MAX(id), 0) FROM incidents));

ALTER TABLE settings ADD COLUMN mcp_enabled INTEGER NOT NULL DEFAULT 0;
