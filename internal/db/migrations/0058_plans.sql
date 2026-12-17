-- Spec 114, ADR-0023: what an agent asked Epiak to do, kept until a person decides it, and how each
-- item of it ended. A plan is one kind of action on a list of objects that is fixed when it is
-- made: approved, exactly those items run, one after another, as the person who approved.
-- Transient like the conversations it comes from (it names people and is theirs): a backup without
-- history leaves it out. Times are UTC RFC 3339 text, as everywhere else.
CREATE TABLE plans (
    id              INTEGER PRIMARY KEY AUTOINCREMENT, -- never used again: a card left open cannot decide a newer plan
    user_id         INTEGER REFERENCES users (id) ON DELETE CASCADE,         -- NULL: the learning mode's, any operator decides
    conversation_id INTEGER REFERENCES conversations (id) ON DELETE CASCADE, -- NULL likewise
    agent           TEXT    NOT NULL,                     -- the agent that asked, for the audit log
    action          TEXT    NOT NULL,                     -- a catalogue name ("PATCH /checks/{id}") or a pair's ("accept_rewrites")
    risk            TEXT    NOT NULL CHECK (risk IN ('read', 'own', 'change', 'alone')),
    note            TEXT    NOT NULL DEFAULT '',          -- the agent's words, shown as the agent's
    secrets         TEXT    NOT NULL DEFAULT '[]',        -- the fields the person types on approval; never their values
    state           TEXT    NOT NULL DEFAULT 'waiting'
                    CHECK (state IN ('waiting', 'running', 'done', 'stopped', 'interrupted', 'declined', 'expired')),
    detail          TEXT,                                 -- why it stopped: {"code": …, "params": {…}}
    created_at      TEXT    NOT NULL,
    expires_at      TEXT    NOT NULL,
    decided_at      TEXT,
    decided_by      TEXT,
    decided_in      TEXT    CHECK (decided_in IN ('interface', 'telegram')),
    CHECK ((user_id IS NULL) = (conversation_id IS NULL))
);

CREATE INDEX plans_conversation ON plans (conversation_id) WHERE conversation_id IS NOT NULL;
CREATE INDEX plans_state ON plans (state);

-- One row per object of a plan, in the order shown. args is exactly what runs; changes is what the
-- card shows of it ([{field, before, after}]); version is the object's when it was shown.
CREATE TABLE plan_items (
    plan_id INTEGER NOT NULL REFERENCES plans (id) ON DELETE CASCADE,
    n       INTEGER NOT NULL,                                  -- 1, 2, 3… inside the plan
    name    TEXT    NOT NULL,                                  -- the object as the person knows it
    args    TEXT    NOT NULL,
    version TEXT    NOT NULL DEFAULT '',
    changes TEXT    NOT NULL DEFAULT '[]',
    chosen  INTEGER NOT NULL DEFAULT 1,
    state   TEXT    NOT NULL DEFAULT 'waiting'
            CHECK (state IN ('waiting', 'running', 'done', 'failed', 'skipped', 'left', 'unknown')),
    detail  TEXT,                                              -- {"code": …, "params": {…}}
    answer  TEXT,                                              -- a reading's answer, for the pair that follows it
    at      TEXT,                                              -- when it ended
    PRIMARY KEY (plan_id, n)
);
