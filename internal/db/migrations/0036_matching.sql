-- Spec 069: one object from several sources (ADR-0017, issue #115).
--
-- What each source says a host is: the identifiers a plugin's object carries, and the machine-id,
-- hostname and MAC addresses an agent reports. Replaced as a set each time a source reports.
CREATE TABLE host_identifiers (
    host_id INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    source  TEXT    NOT NULL CHECK (source IN ('agent', 'plugin')),
    kind    TEXT    NOT NULL,           -- name, address, hostname, mac, machine-id, proxmox.vmid...
    value   TEXT    NOT NULL,           -- lower case; a MAC with colons
    scope   TEXT    NOT NULL DEFAULT '', -- namespaced kinds only: the cluster a vmid belongs to
    PRIMARY KEY (host_id, source, kind, value)
);
CREATE INDEX host_identifiers_value ON host_identifiers (kind, value);

-- What an administrator (or the matching itself) decided about a plugin object and a host.
-- 'linked': the host reads the object; the snapshot lets an undo give the object its own host back.
-- 'dismissed': never suggested again (also what an undone link becomes).
CREATE TABLE host_matches (
    id            INTEGER PRIMARY KEY,
    host_id       INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    plugin_id     INTEGER NOT NULL REFERENCES plugins (id) ON DELETE CASCADE,
    plugin_object TEXT    NOT NULL,
    state         TEXT    NOT NULL CHECK (state IN ('linked', 'dismissed')),
    auto          INTEGER NOT NULL DEFAULT 0, -- linked by itself, on equal name and address
    reasons       TEXT    NOT NULL DEFAULT '[]',
    snapshot      TEXT    NOT NULL DEFAULT '{}',
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL,
    UNIQUE (host_id, plugin_id, plugin_object)
);
