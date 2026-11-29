# Feature Specification: Remote-Write Ingestion from Prometheus

**Feature Branch**: `remote-write`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #89, "Remote-write ingestion from Prometheus": "Receive data from an existing
Prometheus. Opt-in, with the incoming series count visible and a cap."

**Decisions this spec builds on**: ADR-0010 (Prometheus-compatible API: Epiak speaks the protocol
others already speak), ADR-0004 (only `internal/store` touches the TSDB), ADR-0011 (resource
budget: a cap on what an outsider can make Epiak hold), ADR-0012 (licenses: no new dependency
here; snappy and `prompb` are already in `go.mod`). Spec 003 gave agents a remote-write path
(`/agent/v1/write`, mTLS); this is a second, separate door for a Prometheus someone already runs.
No new ADR.

## User Scenarios & Testing

### User Story 1 - Point an existing Prometheus at Epiak (P1)

An administrator switches the receiver on in Settings, creates a read-write API token for it, and
adds `remote_write: - url: https://epiak.example.com/api/v1/write` with the token as bearer
credentials to the Prometheus configuration. The data starts to arrive and can be queried through
the Prometheus-compatible API like any other.

**Acceptance Scenarios**:

1. **Given** the receiver is off (the default), **When** anyone posts to `/api/v1/write`, **Then**
   the answer is 404, as if the route did not exist.
2. **Given** it is on and a request carries a valid read-write token, **When** a snappy-compressed
   remote-write 1.0 request arrives, **Then** the samples are stored and the answer is 204.
3. **Given** the stored series, **Then** each carries the label `remote_source` with the token's
   name, and a `host` or `node` label sent by the other Prometheus is kept as `exported_host` /
   `exported_node`: it can never be read as an Epiak host's own data.
4. **Given** no token, a wrong token, a read-scope token, a session cookie, or a token whose owner
   may not operate, **Then** the answer is 401 or 403 and nothing is stored.

### User Story 2 - A cap that protects Epiak (P1)

A misconfigured Prometheus can send millions of series. Each source (token) may keep at most the
cap of active series (default 10,000). Series past it are refused, their samples counted.

**Acceptance Scenarios**:

1. **Given** a source at its cap, **When** a request brings new series, **Then** those series'
   samples are not stored, the series already active keep being stored, and the answer is 400
   `remote_write_capped` (Prometheus does not retry a 4xx: a retry could not help, and it logs the
   refusal on its side).
2. **Given** a series sent nothing for 10 minutes, **Then** it is no longer active, and room is
   freed.
3. **Given** two tokens, **Then** each has its own cap and its own counters.

### User Story 3 - See what arrives (P2)

Settings > Remote write shows, per source: the active series against the cap, samples per second
(last minute), samples stored and samples refused since start, and when it last wrote. The switch
and the cap are edited there.

**Acceptance Scenarios**:

1. **Given** the screen with data arriving, **Then** the numbers above are shown per source; with
   none, a sentence says nothing has arrived yet.
2. **Given** the switch or the cap changed, **Then** it applies at once, is in the audit log, the
   configuration export and the backups (they are Settings fields).

## Requirements

- **FR-001** `POST /api/v1/write`: body snappy-compressed protobuf `WriteRequest` (remote-write
  1.0), at most 8 MiB compressed and 64 MiB decoded (the limits of the agents' path).
- **FR-002** Off by default: settings `remote_write_enabled` (false) and `remote_write_series_cap`
  (10,000; 100 to 1,000,000). Disabled: 404 before any authentication.
- **FR-003** Authentication: an API token of scope `read-write` whose owner has at least the
  operator role. A session or a panel is refused (a Prometheus has no CSRF token).
- **FR-004** The source is the token. Its series carry `remote_source=<token name>`; `host` and
  `node` sent by the sender are renamed `exported_host` / `exported_node`.
- **FR-005** The cap is on series active in the last 10 minutes, per source, in memory (it starts
  empty after a restart; the TSDB is not scanned).
- **FR-006** Counters per source, since start: active series, samples per second over the last
  minute, samples stored, samples refused by the cap, samples dropped otherwise (too old, too new,
  duplicates), histogram samples ignored, last write time. `GET /api/v1/remote-write` returns them
  (administrators).
- **FR-007** Only float samples are stored. Dropped, by design: native histograms (counted),
  exemplars, metadata, remote-write 2.0 (answered 415, `Content-Type` naming the 2.0 message).
- **FR-008** Texts in English and Brazilian Portuguese; guide in both.

## Assumptions

- **Scope.** No new token scope: the table has `CHECK (scope IN ('read','read-write'))` and a new
  scope means rebuilding it. The closest is `read-write` on a user of at least the operator role.
  A dedicated write-only scope would be safer and can follow as its own spec.
- **Refusal is 400, not 429.** Prometheus retries 429 and 5xx forever with backoff and blocks its
  queue; it drops a batch on 4xx. Over the cap is permanent until series expire, so 400.
- **Window of 10 minutes** for "active", twice the longest usual scrape interval plus slack.
- **Counters are in memory** and reset on restart; the series cap too. Not exported as Prometheus
  metrics of Epiak itself: the Settings screen is the visibility asked for.
- **`job` and `instance` are kept as sent**; only `host` and `node` (Epiak's identity labels) are
  moved. `remote_source` is always present, so no series is identical to one of Epiak's own.
- **Token renamed or deleted.** Series keep the name they were written with; a deleted token's
  source disappears from the screen at the next restart.
