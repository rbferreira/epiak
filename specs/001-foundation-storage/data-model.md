# Data Model: Foundation and Storage

Two stores (ADR-0004, ADR-0007): the configuration database (SQLite, `epiak.db`) and the
time-series storage (raw TSDB plus rollup archive). Names below are the database tables and the
on-disk layout. Every editable table has `version INTEGER NOT NULL` for optimistic concurrency
(research R8) and `created_at`, `updated_at` (UTC, RFC 3339).

## Configuration database

### `users`

| Field | Type | Rules |
|---|---|---|
| `id` | integer | primary key |
| `username` | text | unique, 1–64 chars, `[a-z0-9._-]` |
| `password_hash` | text | Argon2id encoded string |
| `role` | text | `admin`, `operator` or `viewer` |
| `language` | text | `en` or `pt-BR`; null = browser language |
| `must_change_password` | bool | true only for the default `admin` before its first change |
| `disabled` | bool | a disabled user cannot log in; their tokens stop working |

- At least one enabled `admin` must exist; the API refuses to disable, demote or delete the last
  one.
- Passwords: at least 12 characters (spec assumption).

### `sessions`

| Field | Type | Rules |
|---|---|---|
| `id_hash` | blob | SHA-256 of the cookie value; primary key |
| `user_id` | integer | references `users` |
| `csrf_token` | text | per session |
| `created_at`, `last_seen_at` | time | idle limit 12 h, absolute limit 7 d |
| `source` | text | client address, for the audit log |

### `api_tokens`

| Field | Type | Rules |
|---|---|---|
| `id` | integer | primary key |
| `user_id` | integer | owner |
| `name` | text | unique per user |
| `hash` | blob | SHA-256 of the token; the token is shown once |
| `prefix` | text | first 8 chars after `epk_`, shown to identify it |
| `scope` | text | `read` or `read-write` |
| `expires_at` | time | nullable |
| `last_used_at` | time | updated at most once a minute |

A token never grants more than its owner's role: a `viewer`'s `read-write` token can only read.

### `login_failures`

Per account and per source address: `key`, `count`, `last_at`, `blocked_until`. Cleared by a
successful login.

### `targets`

| Field | Type | Rules |
|---|---|---|
| `id` | integer | primary key |
| `name` | text | unique; the identity used in export and import |
| `url` | text | `http` or `https` URL of the exporter's metrics path |
| `interval_s` | integer | 10–3600, default 60 |
| `timeout_s` | integer | 1 to `interval_s`, default 10 |
| `labels` | json | object of extra labels; names follow Prometheus rules and must not start with `__` |
| `series_limit` | integer | nullable; default from settings (10,000) |
| `filter_mode` | text | `none`, `keep` or `drop` |
| `filter_patterns` | json | list of metric-name patterns, `*` wildcard; required unless `none` |
| `auth_kind` | text | `none`, `basic` or `bearer` |
| `auth_username` | text | basic only |
| `auth_secret` | blob | sealed (research R9); password or bearer token |
| `tls_ca_pem` | text | nullable custom CA |
| `tls_skip_verify` | bool | default false |
| `enabled` | bool | default true |

Built-in target `epiak` (Epiak's own metrics) exists from the first start, cannot be deleted, and is
not exported.

**Collection status** (in memory, served by the API, not stored): `last_scrape_at`,
`last_duration_ms`, `series_offered`, `series_kept`, `last_error`, `health` (`up`, `down`,
`unknown`).

### `settings`

A single row of named values, each validated:

| Setting | Default | Range |
|---|---|---|
| `raw_retention_days` | 15 | 1–90 |
| `total_retention_days` | 1825 | `raw_retention_days`–1825 |
| `history_retention_days` | null (follows total) | null, or 30–1825 |
| `default_series_limit` | 10000 | 100–1,000,000 |
| `query_timeout_s` | 30 | 1–600 |
| `query_max_samples` | 10,000,000 | 100,000–1,000,000,000 |
| `query_concurrency` | 4 | 1–64 |
| `backup_enabled` | true | |
| `backup_frequency` | `daily` | `hourly`, `daily`, `weekly` |
| `backup_keep` | 7 | 1–365 |
| `backup_dir` | `<data>/backups` | an absolute path writable by Epiak |
| `backup_password` | generated | sealed; never returned by the API |
| `tls_mode` | `self-signed` | `self-signed`, `custom`; `--insecure-http` overrides at start |

### `audit_log`

| Field | Type | Rules |
|---|---|---|
| `id` | integer | primary key |
| `at` | time | |
| `actor_kind` | text | `user`, `token`, `system` |
| `actor_id` | integer | nullable |
| `actor_name` | text | copied at write time, survives deletions |
| `action` | text | stable code, such as `target.update`, `login.failed`, `backup.restore` |
| `object` | text | object kind and name, nullable |
| `detail` | json | changed field names (never secret values), result |
| `source` | text | client address |

Rows older than the history retention are deleted daily (ADR-0007).

### `backup_jobs`

| Field | Type | Rules |
|---|---|---|
| `id` | integer | primary key |
| `kind` | text | `automatic`, `manual`, `pre-migration`, `pre-restore` |
| `parts` | json | subset of `config`, `history`, `metrics` |
| `state` | text | `queued` → `running` → `done` or `failed` |
| `file` | text | path in the backup directory |
| `size_bytes`, `estimated_bytes` | integer | |
| `error` | text | when failed |
| `started_at`, `finished_at` | time | |

A failed `automatic` job is shown in the status endpoint until the next successful one. The jobs
describe the backups of this machine: a restore, with or without history, keeps the installation's
own and never brings back the backup's.

### `schema_version`

One row: the number of the last applied migration. A binary that finds a number higher than its
newest migration refuses to start.

## Time-series storage

```text
<data>/
├── epiak.db            configuration database
├── secret.key          key sealing secret columns (0600)
├── tls/                certificate and key in use
├── tsdb/               raw TSDB instance (WAL, head, blocks)
├── rollups/            rollup archive
│   └── <ULID>/         one block: chunks, index, meta.json, epiak.json
└── backups/            default backup directory
```

### Series

A series is a metric name plus labels. Every collected series carries `job` (the target name) and
`instance` (host and port of the target URL), plus the target's extra labels.

### Rollup block (`epiak.json`)

| Field | Rules |
|---|---|
| `level` | 0–8, the ladder level of ADR-0003 |
| `resolution_s` | 60, 300, 900, 1800, 3600, 7200, 14400, 28800, 86400 |
| `window_start`, `window_end` | UTC, aligned to the level's window size: 1, 7 or 28 days (research R7) |
| `source` | `raw` or `level-<k-1>` |

Inside the block, every rollup series is the original series plus `__epiak_stat__`:

| Kind | `__epiak_stat__` values |
|---|---|
| Gauge, untyped, summary quantile | `min`, `max`, `sum`, `count` |
| Counter, histogram bucket | `increase`, `last` |

The metric type comes from the exporter's metadata; without it, a name ending in `_total`,
`_count`, `_sum` or `_bucket` is treated as a counter, anything else as a gauge.

### Lifecycle of data

```text
collected → raw TSDB ──(age > b(0), rollup built)──▶ level 0 ──▶ … ──▶ level 8 ──(age > R)──▶ deleted
```

- A level `k` window is built once the whole window is older than `b(k)`, the lower age bound of
  level `k`: level 0 from raw data, level `k` from level `k-1`.
- A block is deleted when its window is older than its level's upper bound **and** the next
  level's block for that window exists; level 8 is deleted past `R` (ADR-0004).
- Changing `D` changes the boundaries for windows not yet rolled up; nothing is upsampled.
