-- Initial schema for spec 001 (data-model.md). Times are UTC RFC 3339 text.

CREATE TABLE users (
    id                   INTEGER PRIMARY KEY,
    username             TEXT    NOT NULL UNIQUE,
    password_hash        TEXT    NOT NULL,
    role                 TEXT    NOT NULL CHECK (role IN ('admin', 'operator', 'viewer')),
    language             TEXT             CHECK (language IN ('en', 'pt-BR')),
    must_change_password INTEGER NOT NULL DEFAULT 0,
    disabled             INTEGER NOT NULL DEFAULT 0,
    version              INTEGER NOT NULL DEFAULT 1,
    created_at           TEXT    NOT NULL,
    updated_at           TEXT    NOT NULL
);

CREATE TABLE sessions (
    id_hash      BLOB    PRIMARY KEY,
    user_id      INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    csrf_token   TEXT    NOT NULL,
    source       TEXT    NOT NULL,
    created_at   TEXT    NOT NULL,
    last_seen_at TEXT    NOT NULL
);
CREATE INDEX sessions_user ON sessions (user_id);

CREATE TABLE api_tokens (
    id           INTEGER PRIMARY KEY,
    user_id      INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name         TEXT    NOT NULL,
    hash         BLOB    NOT NULL UNIQUE,
    prefix       TEXT    NOT NULL,
    scope        TEXT    NOT NULL CHECK (scope IN ('read', 'read-write')),
    expires_at   TEXT,
    last_used_at TEXT,
    created_at   TEXT    NOT NULL,
    UNIQUE (user_id, name)
);

CREATE TABLE login_failures (
    key           TEXT    PRIMARY KEY, -- "user:<name>" or "addr:<address>"
    count         INTEGER NOT NULL,
    last_at       TEXT    NOT NULL,
    blocked_until TEXT
);

CREATE TABLE targets (
    id              INTEGER PRIMARY KEY,
    name            TEXT    NOT NULL UNIQUE,
    url             TEXT    NOT NULL,
    interval_s      INTEGER NOT NULL DEFAULT 60 CHECK (interval_s BETWEEN 10 AND 3600),
    timeout_s       INTEGER NOT NULL DEFAULT 10 CHECK (timeout_s >= 1 AND timeout_s <= interval_s),
    labels          TEXT    NOT NULL DEFAULT '{}',
    series_limit    INTEGER,
    filter_mode     TEXT    NOT NULL DEFAULT 'none' CHECK (filter_mode IN ('none', 'keep', 'drop')),
    filter_patterns TEXT    NOT NULL DEFAULT '[]',
    auth_kind       TEXT    NOT NULL DEFAULT 'none' CHECK (auth_kind IN ('none', 'basic', 'bearer')),
    auth_username   TEXT,
    auth_secret     BLOB,
    tls_ca_pem      TEXT,
    tls_skip_verify INTEGER NOT NULL DEFAULT 0,
    enabled         INTEGER NOT NULL DEFAULT 1,
    version         INTEGER NOT NULL DEFAULT 1,
    created_at      TEXT    NOT NULL,
    updated_at      TEXT    NOT NULL
);

-- One row (id = 1). Ranges are validated by the API, which reports the allowed range.
CREATE TABLE settings (
    id                     INTEGER PRIMARY KEY CHECK (id = 1),
    raw_retention_days     INTEGER NOT NULL DEFAULT 15,
    total_retention_days   INTEGER NOT NULL DEFAULT 1825,
    history_retention_days INTEGER,
    default_series_limit   INTEGER NOT NULL DEFAULT 10000,
    query_timeout_s        INTEGER NOT NULL DEFAULT 30,
    query_max_samples      INTEGER NOT NULL DEFAULT 10000000,
    query_concurrency      INTEGER NOT NULL DEFAULT 4,
    backup_enabled         INTEGER NOT NULL DEFAULT 1,
    backup_frequency       TEXT    NOT NULL DEFAULT 'daily' CHECK (backup_frequency IN ('hourly', 'daily', 'weekly')),
    backup_keep            INTEGER NOT NULL DEFAULT 7,
    backup_dir             TEXT,
    backup_password        BLOB,
    backup_password_shown  INTEGER NOT NULL DEFAULT 0, -- a generated password is shown once (FR-022)
    tls_mode               TEXT    NOT NULL DEFAULT 'self-signed' CHECK (tls_mode IN ('self-signed', 'custom')),
    version                INTEGER NOT NULL DEFAULT 1,
    updated_at             TEXT    NOT NULL
);
INSERT INTO settings (id, updated_at) VALUES (1, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));

CREATE TABLE audit_log (
    id         INTEGER PRIMARY KEY,
    at         TEXT    NOT NULL,
    actor_kind TEXT    NOT NULL CHECK (actor_kind IN ('user', 'token', 'system')),
    actor_id   INTEGER,
    actor_name TEXT    NOT NULL,
    action     TEXT    NOT NULL,
    object     TEXT,
    detail     TEXT    NOT NULL DEFAULT '{}',
    source     TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX audit_log_at ON audit_log (at);

CREATE TABLE backup_jobs (
    id              INTEGER PRIMARY KEY,
    kind            TEXT    NOT NULL CHECK (kind IN ('automatic', 'manual', 'pre-migration', 'pre-restore')),
    parts           TEXT    NOT NULL,
    state           TEXT    NOT NULL CHECK (state IN ('queued', 'running', 'done', 'failed')),
    file            TEXT,
    size_bytes      INTEGER,
    estimated_bytes INTEGER,
    error           TEXT,
    started_at      TEXT    NOT NULL,
    finished_at     TEXT
);
