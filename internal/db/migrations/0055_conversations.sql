-- Spec 109, FR-002: the conversations with an agent plugin and their entries. A conversation
-- belongs to the person who opened it and nobody else reads it, an administrator included;
-- removing the user removes their conversations, and removing a conversation removes its entries.
-- Times are UTC RFC 3339 text, as everywhere else.
CREATE TABLE conversations (
    id               INTEGER PRIMARY KEY AUTOINCREMENT, -- never used again: a step still running cannot write into a newer one
    user_id          INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title            TEXT    NOT NULL CHECK (length(title) <= 120), -- the first question, cut
    subject_incident INTEGER,                                     -- NULL when it was not opened about one
    subject_host     TEXT    NOT NULL DEFAULT '',
    agent            TEXT    NOT NULL,                            -- the plugin's agent name when it began
    state            TEXT    NOT NULL DEFAULT 'idle' CHECK (state IN ('idle', 'working')),
    working_since    TEXT,                                        -- when the running step began; NULL while idle
    created_at       TEXT    NOT NULL,
    updated_at       TEXT    NOT NULL                             -- the last entry: pruning counts from here
);

CREATE INDEX conversations_user ON conversations (user_id, updated_at DESC);

-- One row per step of a conversation: what the person wrote, what the agent answered, and what
-- Epiak consulted, ran or proposed between them. body is a JSON object of the contract.
CREATE TABLE conversation_entries (
    id              INTEGER PRIMARY KEY,
    conversation_id INTEGER NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,
    seq             INTEGER NOT NULL, -- 1, 2, 3… inside the conversation
    at              TEXT    NOT NULL,
    role            TEXT    NOT NULL CHECK (role IN ('person', 'agent', 'tool', 'command', 'proposal', 'note')),
    body            TEXT    NOT NULL,
    tokens_in       INTEGER NOT NULL DEFAULT 0,
    tokens_out      INTEGER NOT NULL DEFAULT 0,
    UNIQUE (conversation_id, seq)
);
