# Data Model: Checks and Incidents

New SQLite tables (migration `0002_checks_incidents.sql`) and new settings. Times are stored with
`db.FormatTime`. Configuration tables are exported (spec 001 FR-028); history tables follow the
history retention and are added to `db.HistoryTables`.

## Configuration

### hosts

| Field | Type | Rules |
|---|---|---|
| `id` | integer | key |
| `name` | text | unique; `^[a-z0-9][a-z0-9._-]{0,62}$` |
| `address` | text | DNS name, IPv4 or IPv6 |
| `labels` | json object | Prometheus label names, not starting with `__`; `host`, `check`, `type` reserved |
| `depends_on` | json array | host names; no cycle (research R3) |
| `host_check_id` | integer, null | one of the host's checks; null: the host has no state of its own |
| `version`, `created_at`, `updated_at` | | optimistic concurrency as in spec 001 |

### checks

| Field | Type | Rules |
|---|---|---|
| `id` | integer | key, never reused (`AUTOINCREMENT` since migration 0040, FR-037) |
| `host_id` | integer, null | null for a standalone check; deleting the host deletes its checks |
| `name` | text | unique per host (and among standalone checks); same pattern as host names |
| `type` | text | `ping`, `tcp`, `dns`, `http`, `tls` |
| `params` | json object | per type, below; never holds a secret |
| `secret` | blob, null | sealed basic password or bearer token (HTTP) |
| `interval_s` | integer | default 30; 10 to 3600 |
| `timeout_s` | integer | default 10; 1 to interval |
| `confirm_s` | integer | default 60; 0 to 3600 |
| `severity` | text | `critical`, `high`, `medium`, `info`; default `critical` for a host check, `high` otherwise |
| `flapping` | bool | default true |
| `micro_outages` | bool | default true |
| `reminders` | bool | default true |
| `depends_on` | json array | host names; standalone checks only |
| `enabled` | bool | default true |
| `version`, `created_at`, `updated_at` | | |

Params by type (`address` defaults to the host's address):

| Type | Params |
|---|---|
| `ping` | `address` |
| `tcp` | `address`, `port` (1–65535) |
| `dns` | `name`, `record_type` (`A`, `AAAA`, `CNAME`, `MX`, `NS`, `TXT`, `PTR`, `SRV`), `server` (optional `host:port`), `expected` (optional) |
| `http` | `url`, `method` (default `GET`), `headers` (object), `body`, `expected_status` (default `200-299`; ranges and lists), `expected_content`, `content_match` (`contains` or `regex`), `follow_redirects` (default true), `auth_kind` (`none`, `basic`, `bearer`), `auth_username`, `tls_ca_pem`, `tls_skip_verify` |
| `tls` | `address`, `port` (default 443), `server_name` (default the address), `notice_days` (default 30), `alert_days` (default 14), `tls_ca_pem`, `tls_skip_verify` |

### targets (changed)

| Field | Type | Rules |
|---|---|---|
| `host_id` | integer, null | new: the host the target collects from; null keeps spec 001 behavior |
| `confirm_s` | integer | new: default 60 |

### thresholds

| Field | Type | Rules |
|---|---|---|
| `id` | integer | key |
| `package` | text | the monitoring package that ships it; `(name, package)` unique |
| `name` | text | display name, for example "Disk usage" |
| `expr` | text | PromQL returning one value per series |
| `op` | text | `>` or `<` |
| `unit` | text | `percent` or a unit name for display |
| `value`, `for_s`, `margin`, `severity` | | current values; `margin` null means the default of ADR-0005 |
| `default_value`, `default_for_s`, `default_severity` | | shipped values, for "restore default" |
| `enabled` | bool | |
| `version` | integer | |

### maintenance

| Field | Type | Rules |
|---|---|---|
| `id` | integer | key |
| `object` | text | `host:<name>` or `check:<id>` |
| `kind` | text | `switch`, `once`, `weekly`, `monthly`, `cron` |
| `starts_at`, `ends_at` | time | `once`: both; `switch`: `starts_at` only, open until switched off |
| `weekdays` | integer | `weekly`: bit mask, Sunday = bit 0 |
| `month_day` | integer | `monthly`: 1–31 (the last day in shorter months) |
| `month_week` | integer | `monthly`: 1–4, or 5 for the last such weekday, with `month_weekday` |
| `month_weekday` | text | `monthly`: `sun` to `sat`, with `month_week` |
| `cron` | text | `cron`: five fields (minute hour day month weekday), in the configured time zone |
| `local_start` | text | `weekly`, `monthly`: `HH:MM` in the configured time zone |
| `duration_s` | integer | recurring kinds: 60 s to 7 days |
| `note` | text | free text |
| `created_by` | text | user name |
| `version`, `created_at`, `updated_at` | | |

### channels

| Field | Type | Rules |
|---|---|---|
| `id` | integer | key |
| `name` | text | unique; host-name pattern |
| `kind` | text | `telegram` or `webhook` |
| `language` | text | `en` or `pt-BR` |
| `params` | json object | Telegram: `chat_id`; webhook: `url` |
| `secret` | blob | sealed: Telegram bot token or webhook secret |
| `templates` | json object | event → override text (Telegram only) |
| `enabled` | bool | |
| `version`, `created_at`, `updated_at` | | |

### settings (new columns)

| Field | Default | Range |
|---|---|---|
| `public_url` | empty | an `https://` or `http://` URL, or empty |
| `timezone` | machine's zone | an IANA zone name |
| `check_retry_s` | 10 | 5 to 60 |
| `flap_changes` | 4 | 2 to 50 |
| `flap_window_s` | 1800 | 60 to 86400 |
| `flap_quiet_s` | 1800 | 60 to 86400 |
| `reminder_critical_s` | 1800 | 300 to 86400 |
| `reminder_high_s` | 7200 | 300 to 86400 |
| `blip_count` | 15 | 2 to 1000 |
| `blip_window_s` | 1800 | 60 to 86400 |
| `blip_severity` | `medium` | a severity |

## History

### incidents

| Field | Type | Notes |
|---|---|---|
| `id` | integer | key, shown to users as `#id` |
| `root` | text | object key (research R2) |
| `root_name` | text | display name at opening |
| `severity` | text | |
| `state` | text | `open`, `unstable`, `resolved` |
| `reason` | text | last failure reason |
| `maintenance` | bool | opened in maintenance and not notified yet |
| `notified` | bool | the opening was notified |
| `acknowledged_by`, `acknowledged_at` | text, time | user name, or Telegram name with "(Telegram)" |
| `opened_at`, `resolved_at` | time | |
| `resolution` | text | `recovered`, `merged`, `removed`, `no_data` |
| `merged_into` | integer, null | |
| `last_reminder_at` | time, null | |
| `changes` | integer | state changes while unstable, for the summary |

### incident_impacts

`incident_id`, `object`, `name`, `since`, `recovered_at` (null while failing). Key
`(incident_id, object)`.

### incident_events

`id`, `incident_id`, `at`, `kind` (`opened`, `impacted`, `impact_recovered`, `unstable`,
`change`, `still_down`, `reminder`, `acknowledged`, `maintenance_started`, `maintenance_ended`,
`notified`, `merged`, `resolved`), `actor`, `detail` (json).

### deliveries

| Field | Type | Notes |
|---|---|---|
| `id` | integer | key; the webhook delivery id |
| `channel_id` | integer | cascade delete with the channel |
| `incident_id` | integer, null | null for lifecycle messages |
| `event` | text | `opened`, `reminder`, `unstable`, `still_down`, `acknowledged`, `resolved`, `merged`, `started`, `restarted`, `stopping`, `test` |
| `payload` | json | the event data, rendered at send time |
| `state` | text | `pending`, `sent`, `failed` |
| `attempts`, `next_at`, `last_error` | | |
| `created_at`, `sent_at` | time | |

### incident_messages

`incident_id`, `channel_id`, `message_id` (Telegram). Key `(incident_id, channel_id)`.

## State transitions

```text
                 confirm / flapping                    root recovers
 (no incident) ─────────────────────▶ open ──────────────────────────▶ resolved
                                       │  ▲                                ▲
                       4 changes / 30m │  │ 30m quiet, still down          │ 30m quiet, up
                                       ▼  │                                │
                                     unstable ─────────────────────────────┘
```

Acknowledgment and maintenance are flags on `open` and `unstable` incidents, not states.
