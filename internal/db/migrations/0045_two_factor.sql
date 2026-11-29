-- Spec 089 (ADR-0020): two-factor sign-in, the session list and re-authentication.

-- The TOTP secret, sealed with the installation's key (associated data users/<id>/totp); set by
-- the set-up, in use once totp_enabled. totp_last_step is the last time step accepted: only a
-- later one passes, so a code works once.
ALTER TABLE users ADD COLUMN totp_sealed BLOB;
ALTER TABLE users ADD COLUMN totp_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN totp_enabled_at TEXT;
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;

-- Single-use recovery codes, stored as SHA-256 of the user id and the code (80 random bits each).
CREATE TABLE recovery_codes (
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    hash    BLOB    NOT NULL,
    used_at TEXT,
    PRIMARY KEY (user_id, hash)
);

-- What the session list shows and re-authentication needs. public_id is the only identifier ever
-- shown; id_hash stays the only lookup key of a cookie.
ALTER TABLE sessions ADD COLUMN public_id TEXT;
ALTER TABLE sessions ADD COLUMN user_agent TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN reauth_until TEXT;
ALTER TABLE sessions ADD COLUMN second_factor TEXT NOT NULL DEFAULT '';
UPDATE sessions SET public_id = lower(hex(randomblob(16))) WHERE public_id IS NULL;
CREATE UNIQUE INDEX sessions_public_id ON sessions (public_id);

-- A sign-in between the password and the code: not a session. Stored hashed, 5 minutes, 5 codes.
CREATE TABLE login_pending (
    hash       BLOB    PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    source     TEXT    NOT NULL,
    user_agent TEXT    NOT NULL DEFAULT '',
    device     BLOB,
    attempts   INTEGER NOT NULL DEFAULT 0,
    expires_at TEXT    NOT NULL
);

-- Who must have it. A new database (no user yet) requires it of administrators; an existing one
-- keeps signing in as before until an administrator decides.
ALTER TABLE settings ADD COLUMN two_factor_policy TEXT NOT NULL DEFAULT 'off'
    CHECK (two_factor_policy IN ('off', 'admins', 'everyone'));
UPDATE settings SET two_factor_policy = 'admins' WHERE id = 1 AND NOT EXISTS (SELECT 1 FROM users);
