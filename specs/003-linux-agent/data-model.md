# Data Model: Linux Agent

New SQLite tables and changes (migration `0003_agent.sql`), new settings, and the agent's files on
the host. Times are stored with `db.FormatTime`. History tables follow the history retention and
join `db.HistoryTables`; agent credentials and enrollment tokens are not exported (spec 001
FR-028: secrets and per-installation state stay behind).

## Server: configuration and state

### agent_ca (one row)

| Field | Type | Rules |
|---|---|---|
| `cert` | text | PEM of Epiak's agent CA (research R3) |
| `key` | blob | sealed private key |
| `server_cert`, `server_key` | text, blob | the certificate for `agents.epiak.invalid` (research R4), key sealed |
| `server_not_after` | text | renewed by the server at two thirds of its lifetime |

A restore brings the CA back with the database, so agents keep working after moving the server.

### enrollment_tokens

| Field | Type | Rules |
|---|---|---|
| `hash` | text | key; SHA-256 of the token |
| `host_id` | integer | the host it enrolls; deleting the host deletes its tokens |
| `created_by` | text | user |
| `expires_at` | text | creation + 1 hour |
| `used_at` | text, null | set in the enrollment transaction; a used or expired token is refused |

Expired tokens are deleted by the daily cleanup.

### agents (one per enrolled host)

| Field | Type | Rules |
|---|---|---|
| `host_id` | integer | key; deleting the host deletes the row, which revokes the agent (FR-021) |
| `cert_serial` | text | serial of the current client certificate; the only one accepted |
| `cert_not_after` | text | |
| `version` | text | announced in the hello |
| `arch` | text | `amd64` or `arm64` |
| `enrolled_at` | text | |
| `last_seen_at` | text, null | last heartbeat or write |
| `clock_skew_ms` | integer | agent clock minus server clock, last heartbeat (research R16) |
| `files` | json array | `{path, state: loaded | ignored, reason}` as last reported (FR-012) |
| `buffer_state` | text | `ok`, `buffering`, `unavailable` |
| `update_state` | text, null | `pending`, `downloading`, `trial`, `failed: <reason>`, cleared on success |

Connected or not is in memory (an open stream), not stored.

### checks: type `local`

Migration 0003 rebuilds `checks` to allow type `local`. For a local check:

| Param | Rules |
|---|---|
| `run` | the command, as written in the host's file; read-only |
| `every_s` | interval from the file; copied to `interval_s` |
| `timeout_s` | from the file; default the interval |
| `file` | path of the file that defines it |

Name, `params` and the interval come from the agent and cannot be changed through the API.
Severity (default `high`), confirmation, flapping, micro-outages, reminders and `enabled` are
server-side settings, as for other checks. A local check that disappears from the host's files is
deleted, which closes its open incident as "object removed".

### agent_actions

| Field | Type | Rules |
|---|---|---|
| `host_id`, `name` | | key; name `^[a-z0-9][a-z0-9_.-]{0,62}$` |
| `timeout_s` | integer | from the file; 1 to 3600, default 60 |
| `file` | text | path of the file that defines it |

Replaced as a whole each time the agent reports its files. The command is not stored on the server.

### settings

| Field | Type | Rules |
|---|---|---|
| `agent_auto_update` | bool | default false (FR-019) |

## Server: history

History rows name the host (`host`, its name) instead of referring to its row: history outlives
the host, and a restore without history copies it between installations whose host ids differ.

### action_runs

| Field | Type | Rules |
|---|---|---|
| `id` | integer | key |
| `host`, `action` | text | |
| `requested_by` | text | user |
| `requested_at`, `finished_at` | text | |
| `state` | text | `sent`, `running`, `done`, `timed_out`, `refused`, `agent_offline` |
| `exit_code` | integer, null | |
| `output` | text | first 4 KiB of combined output |

Every run is also an audit entry (`action.run`), with the host, the action, the state and the user.

### agent_gaps

| Field | Type | Rules |
|---|---|---|
| `host` | text | |
| `from_at`, `to_at` | text | first and last sample time dropped |
| `samples` | integer | |
| `reported_at` | text | |

### agent_updates

| Field | Type | Rules |
|---|---|---|
| `id` | integer | key |
| `host` | text | |
| `from_version`, `to_version` | text | |
| `wave` | integer | 0 for a manual update, 1 or 2 for automatic waves |
| `state` | text | `pending`, `done`, `failed`, `rolled_back` |
| `started_at`, `finished_at` | text | |
| `error` | text | |

## Incident engine objects

| Key | Name | Parent | Severity |
|---|---|---|---|
| `agent:<host>` | "agent not reporting" | `host:<host>` | High |
| `check:<id>` (type `local`) | the check's display name | `host:<host>` | the check's |

## On the host

| Path | Owner, mode | Content |
|---|---|---|
| `/usr/local/bin/epiak-agent` (and `.prev`, `.new` during an update) | root, 0755 | the binary |
| `/etc/epiak/agent.yaml` | root, 0600 | `server_url` and `host`; the enrollment token never reaches the disk |
| `/var/lib/epiak-agent/` | root, 0700 | `identity.pem` (key, certificate and CA in one file, replaced by one rename), `agent.key`, `agent.crt`, `ca.crt` (the same, for the earlier layout), `buffer/` segments |
| `/etc/epiak/actions.d/*.yaml` | root, not group/other-writable | local checks and actions (research R17) |
| `/etc/systemd/system/epiak-agent.service` | root, 0644 | `Restart=always` |

### Actions file

```yaml
actions:
  restart-nginx:
    run: systemctl restart nginx
    timeout: 30s        # default 60s, at most 1h

checks:
  mail-queue:
    run: /usr/local/bin/count-mail-queue.sh
    every: 60s          # 10s to 1h
    timeout: 20s        # default: every
```

Unknown keys make the file invalid, so a typo is reported instead of ignored silently.

## State transitions

```text
host:            no agent ── install command ──> token issued ── enroll ──> enrolled
enrolled agent:  connected <── stream opens / closes ──> disconnected (60 s → agent incident)
update:          pending → downloading → trial ──(connects within 60 s)──> done
                                           └──(fails or times out)──> failed, previous binary kept
action run:      sent → running → done | timed_out ; sent → refused ; sent → agent_offline
```
