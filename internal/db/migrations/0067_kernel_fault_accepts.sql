-- Spec 121: a person's word that a fault the kernel of a host logs is known and harmless. While
-- the kernel logs that fault and no other of its flag, on that release, the flag's threshold is
-- not watched for the host; another fault, or another release, is evaluated again. One per host
-- and flag. Configuration (ADR-0007). Times are UTC RFC 3339 text, as everywhere else.
CREATE TABLE kernel_fault_accepts (
    id          INTEGER PRIMARY KEY,
    host_id     INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    flag        TEXT    NOT NULL,
    fault       TEXT    NOT NULL, -- file:line, or the kernel's words when it gave no place
    release     TEXT    NOT NULL, -- the kernel's
    accepted_by TEXT    NOT NULL,
    accepted_at TEXT    NOT NULL,
    UNIQUE (host_id, flag)
);
