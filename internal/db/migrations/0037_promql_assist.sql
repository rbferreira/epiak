-- Spec 072: PromQL written from a plain-language question (AIOps item 4). The fifth model feature
-- (ADR-0016): its switch, model and default sit in ai_features like the others. SQLite cannot change
-- a CHECK constraint, so the table is rebuilt with the same rows (the spec 044 pattern); nothing
-- refers to it.
CREATE TABLE ai_features_new (
    feature     TEXT    PRIMARY KEY CHECK (feature IN ('probable_cause', 'incident_summary', 'draft_rewrite', 'health_summary', 'promql_assist')),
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
INSERT INTO ai_features (feature) VALUES ('promql_assist');

-- A rating of a suggestion (spec 072). A suggestion is not kept until a person rates it: its token
-- is the key, its query and model are copied here so the rating means something on its own. The
-- latest rating of a token replaces the earlier one (as cause_ratings does for incidents).
CREATE TABLE promql_ratings (
    token    TEXT    PRIMARY KEY,
    verdict  TEXT    NOT NULL CHECK (verdict IN ('up', 'down')),
    model    TEXT    NOT NULL DEFAULT '',
    query    TEXT    NOT NULL,
    rated_by TEXT    NOT NULL,
    rated_at TEXT    NOT NULL
);
CREATE INDEX promql_ratings_at ON promql_ratings (rated_at);
