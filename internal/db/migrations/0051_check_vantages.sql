-- Spec 092, ADR-0021: checks run from several vantages. A check runs from the server unless
-- vantage_server is 0, and from the agent of every host listed in check_vantages; vantage_rule says
-- whether it is down when every vantage that knows fails ('all') or when one does ('any'). Every
-- existing check stays the server alone. Removing the check or the host removes the row.
ALTER TABLE checks ADD COLUMN vantage_server INTEGER NOT NULL DEFAULT 1;
ALTER TABLE checks ADD COLUMN vantage_rule   TEXT    NOT NULL DEFAULT 'all' CHECK (vantage_rule IN ('all', 'any'));

CREATE TABLE check_vantages (
    check_id INTEGER NOT NULL REFERENCES checks (id) ON DELETE CASCADE,
    host_id  INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    PRIMARY KEY (check_id, host_id)
);

-- Whether the host's agent announced it can run checks for the server, and what its host's
-- /etc/epiak/vantage.yaml allows, as the agent last reported it (agentproto.ProbePolicy, JSON; '' when
-- it never reported).
ALTER TABLE agents ADD COLUMN can_probe    INTEGER NOT NULL DEFAULT 0;
ALTER TABLE agents ADD COLUMN probe_policy TEXT    NOT NULL DEFAULT '';
