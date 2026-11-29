-- Spec 062: alert rules written in PromQL, apart from the package thresholds.
CREATE TABLE alert_rules (
    id       INTEGER PRIMARY KEY,
    name     TEXT    NOT NULL UNIQUE,
    expr     TEXT    NOT NULL,
    for_s    INTEGER NOT NULL DEFAULT 0,
    severity TEXT    NOT NULL CHECK (severity IN ('critical', 'high', 'medium', 'info')),
    labels   TEXT    NOT NULL DEFAULT '{}',
    enabled  INTEGER NOT NULL DEFAULT 1,
    version  INTEGER NOT NULL DEFAULT 1
);
