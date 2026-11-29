-- Spec 002, FR-037 (issue #270): a check's id is never given again. Everything refers to a check
-- as "check:<id>", and an INTEGER PRIMARY KEY alone gives the next check the id of the last one
-- removed. checks is rebuilt with AUTOINCREMENT, as 0039_speed_check.sql rebuilt it; no table
-- refers to checks, so dropping the old one cascades nowhere.
CREATE TABLE checks_new (
    id            INTEGER PRIMARY KEY AUTOINCREMENT, -- never reused
    host_id       INTEGER REFERENCES hosts (id) ON DELETE CASCADE,
    name          TEXT    NOT NULL,
    type          TEXT    NOT NULL CHECK (type IN ('ping', 'tcp', 'dns', 'http', 'tls', 'local', 'speed')),
    params        TEXT    NOT NULL DEFAULT '{}',
    secret        BLOB,
    interval_s    INTEGER NOT NULL DEFAULT 30 CHECK (interval_s BETWEEN 10 AND 86400),
    timeout_s     INTEGER NOT NULL DEFAULT 10 CHECK (timeout_s >= 1 AND timeout_s <= interval_s),
    confirm_s     INTEGER NOT NULL DEFAULT 60 CHECK (confirm_s BETWEEN 0 AND 3600),
    severity      TEXT    NOT NULL CHECK (severity IN ('critical', 'high', 'medium', 'info')),
    flapping      INTEGER NOT NULL DEFAULT 1,
    micro_outages INTEGER NOT NULL DEFAULT 1,
    reminders     INTEGER NOT NULL DEFAULT 1,
    depends_on    TEXT    NOT NULL DEFAULT '[]',
    enabled       INTEGER NOT NULL DEFAULT 1,
    version       INTEGER NOT NULL DEFAULT 1,
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL,
    recover_s     INTEGER NOT NULL DEFAULT 0 CHECK (recover_s BETWEEN 0 AND 3600)
);
INSERT INTO checks_new SELECT * FROM checks;
DROP TABLE checks;
ALTER TABLE checks_new RENAME TO checks;
CREATE UNIQUE INDEX checks_name ON checks (IFNULL(host_id, 0), name);

-- The highest id ever used is not only the highest alive: whatever still names a removed check
-- counts, and the audit log names those that left nothing else.
CREATE TEMP TABLE check_id_mark AS
SELECT IFNULL(MAX(id), 0) AS id FROM (
    SELECT id FROM checks
    UNION ALL
    SELECT CAST(substr(ref, 7) AS INTEGER) FROM (
        SELECT root AS ref FROM incidents
        UNION ALL SELECT object FROM incident_impacts
        UNION ALL SELECT object FROM audit_log
        UNION ALL SELECT object FROM maintenance
        UNION ALL SELECT root FROM knowledge_entries
        UNION ALL SELECT subject FROM knowledge_subjects
        UNION ALL SELECT 'check:' || ref FROM status_page_entries WHERE kind = 'check'
        UNION ALL SELECT d.value FROM hosts, json_each(hosts.depends_on) AS d
        UNION ALL SELECT d.value FROM checks, json_each(checks.depends_on) AS d
    ) WHERE ref GLOB 'check:[1-9]*' AND substr(ref, 7) NOT GLOB '*[^0-9]*' AND length(ref) <= 24
);

-- An id already given again: the check that has it has history older than itself, under another
-- name. (The same name is the same check to a person, as when an agent's file brings a local check
-- back, and keeps its history.) What is older moves to a number no check has or will have. The
-- audit log is a record of what was done and stays as written.
CREATE TEMP TABLE check_id_reused AS
SELECT 'check:' || r.id AS old_key,
       'check:' || ((SELECT id FROM check_id_mark) + ROW_NUMBER() OVER (ORDER BY r.id)) AS new_key,
       r.created_at
FROM (
    SELECT DISTINCT c.id, c.created_at
    FROM checks AS c
    LEFT JOIN hosts AS h ON h.id = c.host_id
    JOIN (
        SELECT root AS key, root_name AS name, opened_at AS at FROM incidents
        UNION ALL SELECT object, name, since FROM incident_impacts
    ) AS was ON was.key = 'check:' || c.id
    WHERE was.at < c.created_at AND was.name <> IFNULL(h.name || '/', '') || c.name
) AS r;

UPDATE incidents SET root = r.new_key
FROM check_id_reused AS r
WHERE incidents.root = r.old_key AND incidents.opened_at < r.created_at;

UPDATE incident_impacts SET object = r.new_key
FROM check_id_reused AS r
WHERE incident_impacts.object = r.old_key AND incident_impacts.since < r.created_at;

-- Knowledge goes with it: what was written before the check existed, and what was drafted later
-- from the moved incidents alone (the drafter runs after the incident closes).
CREATE TEMP TABLE check_id_entries AS
SELECT DISTINCT e.id AS entry_id, r.old_key, r.new_key
FROM check_id_reused AS r
JOIN knowledge_entries AS e
  ON e.root = r.old_key
  OR EXISTS (SELECT 1 FROM knowledge_subjects AS s WHERE s.entry_id = e.id AND s.subject = r.old_key)
WHERE e.created_at < r.created_at
   OR (EXISTS (SELECT 1 FROM knowledge_incidents AS l JOIN incidents AS i ON i.id = l.incident_id
               WHERE l.entry_id = e.id AND i.root = r.new_key)
       AND NOT EXISTS (SELECT 1 FROM knowledge_incidents AS l JOIN incidents AS i ON i.id = l.incident_id
                       WHERE l.entry_id = e.id AND i.root = r.old_key));

UPDATE knowledge_entries SET root = m.new_key
FROM check_id_entries AS m
WHERE knowledge_entries.id = m.entry_id AND knowledge_entries.root = m.old_key;

UPDATE knowledge_subjects SET subject = m.new_key
FROM check_id_entries AS m
WHERE knowledge_subjects.entry_id = m.entry_id AND knowledge_subjects.subject = m.old_key;

DELETE FROM sqlite_sequence WHERE name = 'checks';
INSERT INTO sqlite_sequence (name, seq)
SELECT 'checks', (SELECT id FROM check_id_mark) + (SELECT COUNT(*) FROM check_id_reused);

DROP TABLE check_id_entries;
DROP TABLE check_id_reused;
DROP TABLE check_id_mark;
