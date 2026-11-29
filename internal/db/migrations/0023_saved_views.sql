-- Saved views (spec 047): a name for the object list's and Insights' filter (search text and label),
-- kept per user. Only the two filters are stored; the rest of the link stays in the URL.
CREATE TABLE saved_views (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       TEXT    NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    search     TEXT    NOT NULL DEFAULT '' CHECK (length(search) <= 200),
    label      TEXT    NOT NULL DEFAULT '' CHECK (length(label) <= 200),
    version    INTEGER NOT NULL DEFAULT 1,
    created_at TEXT    NOT NULL,
    UNIQUE (user_id, name),
    CHECK (search <> '' OR label <> '')
);

CREATE INDEX saved_views_user ON saved_views (user_id, id);
