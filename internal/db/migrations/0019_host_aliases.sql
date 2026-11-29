-- Spec 036: the names a host had before it was renamed. The samples already stored carry the host
-- label they were written with and are never rewritten; the query layer reads this table to show
-- a renamed host's history under its current name. A row is kept for as long as the host is; the
-- name is unique, so no other host takes a name whose history is this host's.

CREATE TABLE host_aliases (
    alias      TEXT    PRIMARY KEY,
    host_id    INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    renamed_at TEXT    NOT NULL
);
CREATE INDEX host_aliases_host ON host_aliases (host_id);
