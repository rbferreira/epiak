-- Spec 119: machines that lost power together, kept as one outage with the hosts that went down.
CREATE TABLE outages (
    id         INTEGER PRIMARY KEY,
    started_at TEXT    NOT NULL UNIQUE, -- when Epiak was last known alive before it
    ended_at   TEXT    NOT NULL         -- when Epiak came back
);

-- By the hosts' ids, so they follow a rename and go with the host.
CREATE TABLE outage_hosts (
    outage_id  INTEGER NOT NULL REFERENCES outages (id) ON DELETE CASCADE,
    host_id    INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    machine_id INTEGER REFERENCES hosts (id) ON DELETE SET NULL, -- the node it runs on; NULL for a machine
    unclean    INTEGER NOT NULL DEFAULT 0, -- its agent said the shutdown was not clean
    back_at    TEXT,                       -- when it started again; NULL while it has not
    PRIMARY KEY (outage_id, host_id)
);
CREATE INDEX outage_hosts_host ON outage_hosts (host_id);
CREATE INDEX outage_hosts_machine ON outage_hosts (machine_id);
