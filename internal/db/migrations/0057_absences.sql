-- Spec 111: the time Epiak itself was away. Each start records one absence, from when the run
-- before it stopped (or was last known alive) to the start; the look back of the first start with
-- this version adds the stretches it finds in the check series. History (ADR-0007).
-- Times are UTC RFC 3339 text, as everywhere else.
CREATE TABLE absences (
    id         INTEGER PRIMARY KEY,
    started_at TEXT NOT NULL UNIQUE,
    ended_at   TEXT NOT NULL,
    how        TEXT NOT NULL CHECK (how IN ('clean', 'unclean', 'found')),
    CHECK (ended_at > started_at)
);

-- The look back runs once: this row says it ran, and when.
CREATE TABLE absence_lookback (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    done_at TEXT    NOT NULL,
    found   INTEGER NOT NULL DEFAULT 0
);
