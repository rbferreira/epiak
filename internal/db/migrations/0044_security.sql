-- Spec 082, security before going public.

-- E4: the heartbeat address is a bearer secret. It is sealed like the other secrets (the server
-- moves an existing address here at its first start and empties the clear column).
ALTER TABLE settings ADD COLUMN heartbeat_url_sealed BLOB;

-- E6: a new database starts with only linked accounts acknowledging from Telegram. A database
-- that already has users keeps the value it has: 0 there may be a choice or the old default, and
-- turning it on by surprise would stop the acknowledgements of a team that never linked.
UPDATE settings SET telegram_ack_linked_only = 1 WHERE id = 1 AND NOT EXISTS (SELECT 1 FROM users);

-- E7: browsers that logged in before. An attempt carrying one of their cookies is throttled on
-- its own, so someone else's failures cannot lock that browser out. Stored as SHA-256 only.
CREATE TABLE login_devices (
    hash       BLOB    PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at TEXT    NOT NULL,
    expires_at TEXT    NOT NULL
);
CREATE INDEX login_devices_user ON login_devices (user_id);
