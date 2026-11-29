-- Spec 081, part 1: the last container list a host's agent reported, as it came, so that part 2
-- builds the containers table on data already collected. One row per host, replaced by each report;
-- removing the host removes it.
CREATE TABLE agent_containers (
    host_id     INTEGER PRIMARY KEY REFERENCES hosts (id) ON DELETE CASCADE,
    report      TEXT    NOT NULL, -- agentproto.ContainerReport, JSON
    received_at TEXT    NOT NULL
);
