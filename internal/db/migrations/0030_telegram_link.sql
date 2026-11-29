-- Spec 061: Telegram accounts linked to Epiak users. A link is made by pressing Start on a one-time
-- token from the profile; the token is kept only as a hash and lasts 15 minutes. The setting is off
-- by default: "I'm on it" from any configured chat keeps working until an administrator turns it on.

CREATE TABLE telegram_links (
    user_id       INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    telegram_id   INTEGER NOT NULL UNIQUE,
    telegram_name TEXT NOT NULL,
    linked_at     TEXT NOT NULL
);

CREATE TABLE telegram_link_tokens (
    token_hash TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL
);

CREATE INDEX telegram_link_tokens_user ON telegram_link_tokens(user_id);

ALTER TABLE settings ADD COLUMN telegram_ack_linked_only INTEGER NOT NULL DEFAULT 0;
