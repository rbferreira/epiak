-- Spec 062, FR-007 (issue #271): an alert rule's id is never given again, as 0040_check_ids.sql
-- does for checks. Its series are objects "threshold:r<id>/<hash>" and the audit log calls it
-- "rule:<id>"; no table refers to alert_rules.
CREATE TABLE alert_rules_new (
    id       INTEGER PRIMARY KEY AUTOINCREMENT, -- never reused
    name     TEXT    NOT NULL UNIQUE,
    expr     TEXT    NOT NULL,
    for_s    INTEGER NOT NULL DEFAULT 0,
    severity TEXT    NOT NULL CHECK (severity IN ('critical', 'high', 'medium', 'info')),
    labels   TEXT    NOT NULL DEFAULT '{}',
    enabled  INTEGER NOT NULL DEFAULT 1,
    version  INTEGER NOT NULL DEFAULT 1
);
INSERT INTO alert_rules_new SELECT * FROM alert_rules;
DROP TABLE alert_rules;
ALTER TABLE alert_rules_new RENAME TO alert_rules;

-- The highest id ever used, as far as anything still names it. A CAST reads the digits up to "/".
CREATE TEMP TABLE rule_id_mark AS
SELECT IFNULL(MAX(id), 0) AS id FROM (
    SELECT id FROM alert_rules
    UNION ALL
    SELECT CAST(substr(ref, 12) AS INTEGER) FROM (
        SELECT root AS ref FROM incidents
        UNION ALL SELECT object FROM incident_impacts
        UNION ALL SELECT root FROM knowledge_entries
        UNION ALL SELECT subject FROM knowledge_subjects
    ) WHERE ref GLOB 'threshold:r[1-9]*/*' AND length(ref) <= 46
    UNION ALL
    SELECT CAST(substr(object, 6) AS INTEGER) FROM audit_log
    WHERE object GLOB 'rule:[1-9]*' AND substr(object, 6) NOT GLOB '*[^0-9]*' AND length(object) <= 23
);

-- A rule has no creation time; the audit log has it for those made by a person. What is older
-- than the last creation of an id alive is another rule's, and moves to a number no rule has or
-- will have. A rule with no creation on record (imported, or its record pruned) is left as it is.
CREATE TEMP TABLE rule_id_made AS
SELECT r.id, MAX(a.at) AS made_at
FROM alert_rules AS r
JOIN audit_log AS a ON a.object = 'rule:' || r.id AND a.action = 'rule.create'
GROUP BY r.id;

CREATE TEMP TABLE rule_id_reused AS
SELECT 'threshold:r' || o.id || '/' AS old_prefix,
       'threshold:r' || ((SELECT id FROM rule_id_mark) + ROW_NUMBER() OVER (ORDER BY o.id)) || '/' AS new_prefix,
       o.made_at
FROM (
    SELECT DISTINCT m.id, m.made_at
    FROM rule_id_made AS m
    JOIN (
        SELECT root AS key, opened_at AS at FROM incidents
        UNION ALL SELECT object, since FROM incident_impacts
    ) AS was ON was.key GLOB 'threshold:r' || m.id || '/*'
    WHERE was.at < m.made_at
) AS o;

UPDATE incidents SET root = r.new_prefix || substr(incidents.root, length(r.old_prefix) + 1)
FROM rule_id_reused AS r
WHERE incidents.root GLOB r.old_prefix || '*' AND incidents.opened_at < r.made_at;

UPDATE incident_impacts SET object = r.new_prefix || substr(incident_impacts.object, length(r.old_prefix) + 1)
FROM rule_id_reused AS r
WHERE incident_impacts.object GLOB r.old_prefix || '*' AND incident_impacts.since < r.made_at;

CREATE TEMP TABLE rule_id_entries AS
SELECT DISTINCT e.id AS entry_id, r.old_prefix, r.new_prefix
FROM rule_id_reused AS r
JOIN knowledge_entries AS e
  ON e.root GLOB r.old_prefix || '*'
  OR EXISTS (SELECT 1 FROM knowledge_subjects AS s WHERE s.entry_id = e.id AND s.subject GLOB r.old_prefix || '*')
WHERE e.created_at < r.made_at
   OR (EXISTS (SELECT 1 FROM knowledge_incidents AS l JOIN incidents AS i ON i.id = l.incident_id
               WHERE l.entry_id = e.id AND i.root GLOB r.new_prefix || '*')
       AND NOT EXISTS (SELECT 1 FROM knowledge_incidents AS l JOIN incidents AS i ON i.id = l.incident_id
                       WHERE l.entry_id = e.id AND i.root GLOB r.old_prefix || '*'));

UPDATE knowledge_entries SET root = m.new_prefix || substr(knowledge_entries.root, length(m.old_prefix) + 1)
FROM rule_id_entries AS m
WHERE knowledge_entries.id = m.entry_id AND knowledge_entries.root GLOB m.old_prefix || '*';

UPDATE knowledge_subjects SET subject = m.new_prefix || substr(knowledge_subjects.subject, length(m.old_prefix) + 1)
FROM rule_id_entries AS m
WHERE knowledge_subjects.entry_id = m.entry_id AND knowledge_subjects.subject GLOB m.old_prefix || '*';

DELETE FROM sqlite_sequence WHERE name = 'alert_rules';
INSERT INTO sqlite_sequence (name, seq)
SELECT 'alert_rules', (SELECT id FROM rule_id_mark) + (SELECT COUNT(*) FROM rule_id_reused);

DROP TABLE rule_id_entries;
DROP TABLE rule_id_reused;
DROP TABLE rule_id_made;
DROP TABLE rule_id_mark;
