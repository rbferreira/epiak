# Data Model: Web UI

New SQLite tables and changes (migration `0004_ui.sql`), and the shapes the UI reads that are not
stored. Times are stored with `db.FormatTime`. Pinned charts and panel accesses live with the users
and credentials: in backups, never in the configuration export (spec 001 FR-028), so a restore
brings back the backup's own.

## Server: configuration

### users (changed)

| Field | Type | Rules |
|---|---|---|
| `utc` | integer (0/1) | NEW. Show times in UTC instead of the browser's time zone (FR-026). Default 0. Changed by the user themself through `PATCH /users/{id}`, like `language` |

### pinned_charts

| Field | Type | Rules |
|---|---|---|
| `id` | integer | key |
| `user_id` | integer | owner; deleting the user deletes their charts |
| `title` | text | 1 to 100 characters |
| `kind` | text | `host` or `query` (research R9) |
| `host` | text, null | `kind = host`: the host's name. A chart of a removed host stays, and says the host is gone |
| `chart` | text, null | `kind = host`: the chart id of research R7 (`cpu`, `memory`, `filesystems`, `disk`, `network`, `load`) |
| `expr` | text, null | `kind = query`: PromQL, at most 4,000 characters, parsed when saved |
| `unit` | text, null | `kind = query`: `none`, `percent`, `bytes`, `bytes_per_second`, `seconds` |
| `period` | text | `1h`, `6h`, `24h`, `7d`, `30d`, `1y`, `5y` |
| `position` | integer | order on "My charts"; `PUT /me/charts/order` rewrites them all in one transaction |
| `created_at` | text | |
| `version` | integer | for `If-Match`, as other objects |

At most 50 per user (`409 too_many_charts`). `kind` and its fields must agree, or the request is
refused (`400`).

### panels

| Field | Type | Rules |
|---|---|---|
| `id` | integer | key |
| `name` | text | 1 to 60 characters, unique among panels not revoked |
| `created_by` | text | user |
| `created_at` | text | |
| `code_hash` | text, null | SHA-256 of the one-time code; null once claimed |
| `code_expires_at` | text | creation + 10 minutes |
| `token_hash` | text, null | SHA-256 of the panel session's token, set by the claim |
| `claimed_at` | text, null | |
| `last_seen_at` | text, null | written at most once a minute |
| `revoked_at` | text, null | set by `DELETE /panels/{id}`; a revoked panel's row is kept 90 days for the audit, then deleted by the daily cleanup |

State: **waiting** (code not used, not expired) → **claimed** → **revoked**; **waiting** past
the expiry is **expired** and can only be revoked. A claim is accepted only in **waiting**, and sets
`code_hash` to null, `token_hash` and `claimed_at` in one transaction, so a code works once.

## Server: not stored

### Event (`GET /events`, research R4)

| Type | Fields |
|---|---|
| `state` | `key`, `state` (`up`, `down`, `unknown`, `maintenance`, `impacted`), `since` |
| `incident` | `id`, `root`, `state` (`open`, `resolved`), `severity`, `impacted_count`, `acknowledged_by` |
| `config` | `kind` (`hosts`, `checks`, `targets`, `maintenance`) |
| `bye` | `reason` (`session_ended`, `revoked`, `slow`, `shutdown`) |

Events never carry a secret or a check's parameters. A panel's stream carries `state` and
`incident` events and `config` events of kind `hosts` and `checks` only.

### Overview (`GET /overview`, research R5)

```text
{
  "counts":    { "up": n, "down": n, "impacted": n, "maintenance": n, "unknown": n },
  "incidents": [ incident summaries, as GET /incidents?state=open ],
  "objects":   [ { "key", "name", "kind": "host" | "check" | "target", "state", "since"?,
                   "labels"?, "incident"?, "problems" } ]
}
```

`objects` holds every host, standalone check and collection target with no host, in name order;
the UI sorts problems first. What is attached to a host is summarized in its row: `problems` counts,
for a host that is up, its checks, targets and agent that are not.

## Series (changed)

Samples scraped from a target attached to a host carry `host="<host name>"`; a `host` label sent
by the exporter is kept as `exported_host`, as for `job` and `instance` (research R6). `host` is
reserved among a target's own labels. Targets with no host are unchanged.

## Browser

| Key (`localStorage`) | Value |
|---|---|
| `epiak.theme` | `system` (default), `light` or `dark` |

The CSRF token is kept in memory only; nothing else about the session is stored by the page.
