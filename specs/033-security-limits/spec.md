# Feature Specification: Security Limits

**Feature Branch**: `sec-limits`

**Created**: 2026-11-14

**Status**: Draft

**Input**: Three follow-ups from the code review of 2026-11-13, left open as GitHub issues #95, #97
and #98: refused enrollments are audited without a limit; a viewer can hold any number of live
event streams; the Prometheus-compatible series and label queries are unbounded.

**Decisions this spec builds on**: spec 001 (the Prometheus-compatible API, its limits table),
spec 003 (agent enrollment, one-time tokens), spec 004 (the event stream, `GET /events`). No new
ADR: nothing here changes a decision.

## The problems

- **#95** Every refused enrollment writes an `agent.enroll_refused` audit entry. A source that
  guesses tokens fills the audit log, and the history retention, with its attempts.
- **#97** `GET /events` has a server-wide cap of 64 streams and nothing per viewer. One account, or
  one API token, can hold all 64 and leave every other screen on polling.
- **#98** `series`, `labels` and `label/<name>/values` answer every match when the client sends no
  `limit`. Over five years of data that is an unbounded answer, from one request.

## User Scenarios & Testing

### User Story 1 - One audit entry per source and minute (P1)

**Acceptance Scenarios**:

1. **Given** a source whose enrollment was refused a moment ago, **When** it is refused again within
   the same minute, **Then** the refusal is answered as before (401, the same body) and no second
   `agent.enroll_refused` entry is written.
2. **Given** two sources refused within the same minute, **Then** each gets its entry.
3. **Given** a source refused again a minute or more after its last audited refusal, **Then** a new
   entry is written.
4. **Given** the server running for days with many sources, **Then** the memory kept for the limit
   holds only the sources of the last minute.

### User Story 2 - A viewer cannot hold every stream (P1)

**Acceptance Scenarios**:

1. **Given** an account with 16 open event streams, **When** it opens a 17th, **Then** the answer is
   429 with code `too_many_own_streams`, and the message says the account follows changes in 16
   screens (English and Portuguese).
2. **Given** a stream that ends (the screen closed, the connection dropped), **Then** its slot is
   free at once for the next stream of that account.
3. **Given** another account, an API token or a panel access, **Then** it has its own limit and is not
   affected by the first.

### User Story 3 - Lists are bounded by default (P2)

**Acceptance Scenarios**:

1. **Given** a `series`, `labels` or `label/<name>/values` request with no `limit`, or `limit=0`,
   **When** there are more than 10,000 items, **Then** the answer holds 10,000 and its `warnings`
   says `results truncated due to limit 10000`.
2. **Given** the same request with a positive `limit`, **Then** the client's limit is honoured as
   before, and a cut answer carries the same warning.
3. **Given** an answer of exactly the limit, **Then** there is no warning.

## Requirements

- **FR-001** A refused enrollment is audited at most once a minute per source address (the port is
  not part of the address). The enrollment answer does not change.
- **FR-002** The per-source memory is pruned as it is used: entries older than a minute are dropped.
- **FR-003** An account (user) or an API token holds at most 16 open `GET /events` streams, a panel
  access at most 32. The next one gets 429 with code `too_many_own_streams`, translated in `en` and
  `pt-BR`, whose `max` parameter is that owner's limit. The server-wide limit of 64 (503
  `too_many_streams`) still applies.
- **FR-004** A slot is released when its stream ends, however it ends.
- **FR-005** `series`, `labels` and `label/<name>/values` answer at most 10,000 items when the
  request sends no `limit` or `limit=0`. A positive `limit` is honoured.
- **FR-006** A list answer that was cut carries `results truncated due to limit <n>` in `warnings`.
  The envelope and the data of query answers do not change.

## Success Criteria

- **SC-001** With a fake clock: two refusals in one minute from one source make one entry; from two
  sources, two; after a minute, a new entry.
- **SC-002** The ninth stream of one account is refused with 429; a stream closed frees its slot.
- **SC-003** A list over the default is cut to 10,000 with the warning; an explicit limit is honoured.
- **SC-004** Nothing else changes: the existing tests of the three packages and the Prometheus
  compatibility fixture pass unchanged.

## Assumptions

- **One minute** between audited refusals from one source address. The entry says nothing about how
  many refusals were not written; the request count is in the access logs. A shorter window would
  still let a guesser fill the log; a longer one would hide a second attack from the same address
  for too long.
- **16 streams per user or API token, 32 per panel access.** A browser opens one stream per tab, so
  a user with several tabs and devices must not be locked out, and an office may run several panel
  screens on one access. A user is all its sessions together. The constants are `maxStreamsPerUser`
  and `maxStreamsPerPanel` in `internal/api/live.go`. The server-wide 64 remains the cap for
  everything together.
- **10,000 items** is the default for a list answer that asks for no limit or `limit=0`. A query that
  reaches it is too broad for a picker or a dashboard. It is not configurable: a setting would be a
  new decision.
- The warning is given also when the client's own explicit limit cuts the answer. Prometheus warns
  when it cuts too; the client asked for less and should know it got less.
- The Prometheus warning text is English, as the other Prometheus-compatible messages (the API is
  consumed by Grafana, not shown to people in Epiak's screens).
- A 429 on `/events` is not shown differently in the UI: the browser's event source cannot read the
  status, so the screen retries as it does for a 503 today. Each retry is one request every five
  seconds from the ninth screen, the same as the existing 503 case.
- No migration. The audit table and the streams are unchanged; the per-source memory and the stream
  counts live in process memory and are gone at restart, as the streams are.
