-- Spec 109: the agent's feature, and repair proposals that belong to a conversation.

-- The feature "agent" sits in ai_features like the others (ADR-0016), off until an administrator
-- turns it on. The table is rebuilt for its CHECK (the pattern of 0054).
CREATE TABLE ai_features_new (
    feature     TEXT    PRIMARY KEY CHECK (feature IN ('probable_cause', 'incident_summary', 'draft_rewrite', 'health_summary',
                                                       'promql_assist', 'host_investigation', 'agent')),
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
INSERT INTO ai_features (feature) VALUES ('agent');

-- A proposal belongs to an investigation of an incident (spec 104) or to a conversation (spec 109),
-- never both. Rebuilt because investigation_id and incident_id become optional; every existing row
-- keeps its id and values. A conversation's proposal keeps what it was about (problem) and what its
-- commands did (outcome, JSON), since there is no session to hold the steps.
CREATE TABLE repair_proposals_new (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    investigation_id INTEGER REFERENCES investigations (id) ON DELETE CASCADE,
    incident_id      INTEGER REFERENCES incidents (id) ON DELETE CASCADE,
    conversation_id  INTEGER REFERENCES conversations (id) ON DELETE CASCADE,
    host             TEXT    NOT NULL,
    commands         TEXT    NOT NULL,
    expect           TEXT    NOT NULL,
    risk             TEXT    NOT NULL,
    problem          TEXT    NOT NULL DEFAULT '',
    outcome          TEXT,
    state            TEXT    NOT NULL CHECK (state IN ('waiting', 'running', 'ran', 'failed', 'declined', 'expired', 'refused')),
    refusal          TEXT,
    automatic        INTEGER NOT NULL DEFAULT 0,
    decided_by       TEXT,
    decided_at       TEXT,
    decline_reason   TEXT,
    held             INTEGER,
    created_at       TEXT    NOT NULL,
    expires_at       TEXT    NOT NULL,
    CHECK ((investigation_id IS NOT NULL AND incident_id IS NOT NULL AND conversation_id IS NULL)
        OR (investigation_id IS NULL AND conversation_id IS NOT NULL))
);
INSERT INTO repair_proposals_new (id, investigation_id, incident_id, host, commands, expect, risk, state, refusal, automatic,
                                  decided_by, decided_at, decline_reason, held, created_at, expires_at)
    SELECT id, investigation_id, incident_id, host, commands, expect, risk, state, refusal, automatic,
           decided_by, decided_at, decline_reason, held, created_at, expires_at FROM repair_proposals;
DROP TABLE repair_proposals;
ALTER TABLE repair_proposals_new RENAME TO repair_proposals;
CREATE UNIQUE INDEX repair_proposals_investigation ON repair_proposals (investigation_id) WHERE investigation_id IS NOT NULL;
CREATE INDEX repair_proposals_conversation ON repair_proposals (conversation_id) WHERE conversation_id IS NOT NULL;
CREATE INDEX repair_proposals_host ON repair_proposals (host, automatic, decided_at);
