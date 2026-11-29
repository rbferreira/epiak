-- Spec 015: the monthly token cap of the AI features. One row: the cap (0 is no cap), and the last
-- level announced this month (0, 80 or 100) so each is announced once. An incident's cause also keeps
-- why the model was not asked, when the cap was the reason.

CREATE TABLE ai_cap (
    id             INTEGER PRIMARY KEY CHECK (id = 1),
    monthly_tokens INTEGER NOT NULL DEFAULT 0 CHECK (monthly_tokens >= 0),
    version        INTEGER NOT NULL DEFAULT 1,
    updated_at     TEXT,
    updated_by     TEXT    NOT NULL DEFAULT '',
    notified_month TEXT    NOT NULL DEFAULT '',
    notified_level INTEGER NOT NULL DEFAULT 0
);
INSERT INTO ai_cap (id) VALUES (1);

ALTER TABLE incident_causes ADD COLUMN model_skipped TEXT;
