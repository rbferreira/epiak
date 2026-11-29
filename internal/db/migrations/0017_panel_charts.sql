-- Spec 024: a panel shows the overview, a board of charts, or the overview's verdict above a
-- board. Existing panels stay on the overview. A board's charts are definitions of the panel's
-- own, shaped like pinned_charts (spec 004), kept for as long as the panel is.

ALTER TABLE panels ADD COLUMN content TEXT NOT NULL DEFAULT 'overview'
    CHECK (content IN ('overview', 'charts', 'charts_alerts'));

CREATE TABLE panel_charts (
    id         INTEGER PRIMARY KEY,
    panel_id   INTEGER NOT NULL REFERENCES panels (id) ON DELETE CASCADE,
    title      TEXT    NOT NULL CHECK (length(title) BETWEEN 1 AND 100),
    kind       TEXT    NOT NULL CHECK (kind IN ('host', 'query')),
    host       TEXT,
    chart      TEXT,
    expr       TEXT,
    unit       TEXT,
    period     TEXT    NOT NULL,
    position   INTEGER NOT NULL,
    created_at TEXT    NOT NULL,
    CHECK ((kind = 'host' AND host IS NOT NULL AND chart IS NOT NULL AND expr IS NULL AND unit IS NULL)
        OR (kind = 'query' AND expr IS NOT NULL AND unit IS NOT NULL AND host IS NULL AND chart IS NULL))
);
CREATE INDEX panel_charts_panel ON panel_charts (panel_id, position);
