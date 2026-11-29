-- Spec 087, part 2: what a host listens on, which of its ports another machine could reach, the ports
-- an administrator accepted, and a fingerprint of its firewall. The agent reports the lists; the
-- server observes reachability itself with one TCP connect to the host's own address. Deleted with
-- the host.

-- The current listening sockets of a host: one row per protocol, bound address and port.
CREATE TABLE host_listeners (
    id           INTEGER PRIMARY KEY,
    host_id      INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    proto        TEXT    NOT NULL CHECK (proto IN ('tcp', 'udp')),
    addr         TEXT    NOT NULL,
    port         INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535),
    scope        TEXT    NOT NULL CHECK (scope IN ('loopback', 'any', 'specific')),
    process      TEXT    NOT NULL DEFAULT '', -- the owner's command name, cleaned; empty when not found
    ephemeral    INTEGER NOT NULL DEFAULT 0, -- in the kernel's range for outgoing connections: never alerts
    baseline     INTEGER NOT NULL DEFAULT 0, -- there in the host's first report: never "new"
    first_seen   TEXT    NOT NULL,
    last_seen    TEXT    NOT NULL,
    -- Observed from the server: untested (a connect is due), yes, no, or unknown (UDP, loopback,
    -- ephemeral: a connect cannot say).
    reachable    TEXT    NOT NULL DEFAULT 'untested' CHECK (reachable IN ('untested', 'yes', 'no', 'unknown')),
    reachable_at TEXT,
    recheck      INTEGER NOT NULL DEFAULT 0, -- the firewall changed since: connect again
    UNIQUE (host_id, proto, addr, port)
);
CREATE INDEX host_listeners_by_host ON host_listeners (host_id);

-- That the host has reported its listeners once: the first report is a silent baseline.
CREATE TABLE host_ports_state (
    host_id         INTEGER PRIMARY KEY REFERENCES hosts (id) ON DELETE CASCADE,
    first_report_at TEXT NOT NULL,
    received_at     TEXT NOT NULL
);

-- Ports an administrator accepted: they stop alerting. Kept by protocol and port, so they survive
-- the listener closing and coming back.
CREATE TABLE host_accepted_ports (
    host_id     INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    proto       TEXT    NOT NULL CHECK (proto IN ('tcp', 'udp')),
    port        INTEGER NOT NULL,
    accepted_by TEXT    NOT NULL,
    accepted_at TEXT    NOT NULL,
    PRIMARY KEY (host_id, proto, port)
);

-- The last firewall report of a host, and what it did to the host's protection.
CREATE TABLE host_firewall (
    host_id         INTEGER PRIMARY KEY REFERENCES hosts (id) ON DELETE CASCADE,
    report          TEXT    NOT NULL,           -- the cleaned report, JSON
    received_at     TEXT    NOT NULL,
    changed_at      TEXT,                       -- the last change of any kind
    plain_changed_at TEXT,                      -- the last change that said nothing more than "changed"
    protected_once  INTEGER NOT NULL DEFAULT 0, -- a firewall service of the host has been seen running
    weakened_at     TEXT,                       -- the last time rules or a file were lost
    weakened_reason TEXT    NOT NULL DEFAULT '' -- rules_removed or file_gone
);

-- Whether the server may try one connect to a new port of a host it monitors (on by default).
ALTER TABLE settings ADD COLUMN ports_probe INTEGER NOT NULL DEFAULT 1;
