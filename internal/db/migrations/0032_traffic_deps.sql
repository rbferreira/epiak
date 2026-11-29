-- Spec 064: dependencies suggested from traffic. A pair the maintainer dismissed is not suggested
-- again. Both ends are host ids, so a rename keeps it and a removal drops it.

CREATE TABLE traffic_dep_dismissals (
    host_id      INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    target_id    INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    dismissed_at TEXT    NOT NULL,
    PRIMARY KEY (host_id, target_id)
);
