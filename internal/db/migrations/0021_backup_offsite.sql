-- Spec 040: the off-site copy of backups. One row, or none (no off-site copy): the target's kind and
-- its settings without the secret, the secret sealed (Principle VI), and the outcome of the latest copy.

CREATE TABLE backup_offsite (
    id            INTEGER PRIMARY KEY CHECK (id = 1),
    kind          TEXT    NOT NULL CHECK (kind IN ('s3', 'sftp')),
    config        TEXT    NOT NULL, -- JSON: the S3 or SFTP settings, no secret
    secret_sealed BLOB    NOT NULL, -- S3: the secret access key; SFTP: the password or the private key
    version       INTEGER NOT NULL DEFAULT 1,
    updated_at    TEXT    NOT NULL,
    updated_by    TEXT    NOT NULL DEFAULT '',
    last_at       TEXT,
    last_ok       INTEGER,
    last_error    TEXT,
    last_file     TEXT,
    last_bytes    INTEGER
);
