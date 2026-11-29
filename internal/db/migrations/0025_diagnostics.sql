-- Spec 045: a diagnostic run asked from an incident page remembers which incident, so its output
-- joins that incident's timeline when it ends. Runs of ordinary actions leave it empty.

ALTER TABLE action_runs ADD COLUMN incident_id INTEGER;
