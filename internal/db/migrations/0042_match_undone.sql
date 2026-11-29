-- Spec 069, user story 3 (issue #279): undoing a link an administrator confirmed leaves the pair
-- 'undone', not 'dismissed'. It is suggested again and can be joined once more (keeping the other
-- name, for instance), but the matching never joins it by itself: the administrator split it.
-- 'dismissed' stays for "not the same" and for an undone link Epiak had made by itself.
CREATE TABLE host_matches_new (
    id            INTEGER PRIMARY KEY,
    host_id       INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    plugin_id     INTEGER NOT NULL REFERENCES plugins (id) ON DELETE CASCADE,
    plugin_object TEXT    NOT NULL,
    state         TEXT    NOT NULL CHECK (state IN ('linked', 'dismissed', 'undone')),
    auto          INTEGER NOT NULL DEFAULT 0, -- linked by itself, on equal name and address
    reasons       TEXT    NOT NULL DEFAULT '[]',
    snapshot      TEXT    NOT NULL DEFAULT '{}',
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL,
    UNIQUE (host_id, plugin_id, plugin_object)
);
INSERT INTO host_matches_new SELECT * FROM host_matches;
DROP TABLE host_matches;
ALTER TABLE host_matches_new RENAME TO host_matches;
