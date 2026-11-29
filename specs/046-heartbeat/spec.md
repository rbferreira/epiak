# Feature Specification: External Heartbeat (dead man's switch)

**Feature Branch**: `heartbeat`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #69: an opt-in heartbeat. While Epiak is healthy, it pings an address the
administrator chooses (for example a healthchecks.io-style ping URL) every interval. The external
service alerts when the pings stop, which covers the case Epiak cannot report itself: Epiak down,
or its engine stopped.

**Decisions this spec builds on**: ADR-0005 (alerting and notification model: a failing heartbeat
is not an incident of Epiak's), spec 034 (URLs with credentials are refused and never shown),
spec 006 (everything editable on a screen), spec 040 (the off-site copy: a failure there is a
status, not an incident). No new ADR.

## User Scenarios & Testing

### User Story 1 - Epiak pings an address while it is healthy (P1)

**Acceptance Scenarios**:

1. **Given** the default, **Then** nothing is sent: the heartbeat is off.
2. **Given** the heartbeat switched on with a URL and an interval, **When** the interval passes
   and Epiak's engine loop is running, **Then** Epiak sends an HTTP GET to the URL, and again every
   interval; the first ping follows the save at once.
3. **Given** the engine loop has not ticked for 30 seconds, **Then** no ping is sent, so the
   external service sees the silence it is there for.
4. **Given** the URL answers 2xx, **Then** the last result reads "succeeded" with its time.

### User Story 2 - A failing address is shown and logged, never an incident (P1)

**Acceptance Scenarios**:

1. **Given** the URL fails (a refused connection, a timeout, a status other than 2xx), **Then**
   the screen shows the last failure: its time, the HTTP status when there was one, and a short
   reason. Epiak logs one line with the scheme and host of the URL, never its path or query.
2. **Given** the URL fails, **Then** no incident opens or changes, and no notification is sent for
   it. The next interval tries again.

### User Story 3 - The administrator tests the address (P2)

**Acceptance Scenarios**:

1. **Given** a saved URL, **When** *Send now* is pressed, **Then** one GET is sent at once, whether
   the heartbeat is on or off, and the screen shows its result.
2. **Given** no URL saved, **Then** *Send now* is refused with `heartbeat_url` named, and nothing
   is sent.

### User Story 4 - The settings are checked, audited and kept in exports (P2)

**Acceptance Scenarios**:

1. **Given** an interval outside 30 to 86400 seconds, or a URL that is not http(s) with a host, or
   a URL with a user or password, **When** it is saved, **Then** it is refused naming the field and
   nothing changes.
2. **Given** the heartbeat on with no URL, **Then** the save is refused.
3. **Given** a change, **Then** the audit log records the changed fields (as settings do) and
   "Send now" is audited; the URL is never written into the audit log.
4. **Given** the configuration export, **Then** it carries `heartbeat_enabled`, `heartbeat_url`
   and `heartbeat_interval_s`; the URL is exported with credentials removed; importing a file
   without these keys leaves them unchanged.

## Requirements

- **FR-001**: Settings `heartbeat_enabled` (bool, default false), `heartbeat_url` (text, default
  empty) and `heartbeat_interval_s` (30 to 86400, default 60) are read and written through
  `GET`/`PATCH /settings`, validated, audited, exported and imported, and editable in
  *Settings → Server*. Migration `0024_heartbeat.sql` adds the three columns (see Assumptions).
- **FR-002**: `internal/heartbeat` sends the GET. It runs every five seconds, reads the settings,
  and sends when the heartbeat is on, the URL is set, the interval has passed since the last
  send, and the engine is alive (`incident.Engine.Alive`: its loop ticked within 30 s). The
  request has a 10 s timeout and sends the header `User-Agent: Epiak`; a 2xx status is success.
- **FR-003**: The result (time, success, HTTP status, short error without the URL) is kept in
  memory and returned by `GET /status` under `heartbeat`. The heartbeat has no reference to the
  incident engine's reporting: a failure cannot open an incident.
- **FR-004**: `POST /settings/heartbeat/test` sends one GET to the saved URL now, regardless of
  the switch, and answers the result. Administrators only; audited.
- **FR-005**: A URL with a user or password is refused on save (spec 034's rule for stored URLs).
  Exports and any response show the URL without credentials.
- **FR-006**: Texts in both catalogs (`locales/`, `web/app/src/locales/`); the guide in both
  languages (`docs/guide/` and `pt-BR/`); the backlog item moved to Done.

## Assumptions

Made without the maintainer, who could not answer.

- **Storage: one migration.** The brief said "no migration", but a single setting is a column of
  the `settings` row (`0009`, `0014`, `0018` added theirs by migration), and no key-value table
  exists. So `0024_heartbeat.sql` adds three columns, additive and with defaults that keep today's
  behaviour. Numbered `0024` because main took `0022` for escalation while this branch was in review.

- **"Engine running" is measured by its tick.** The engine's loop ticks every 5 s; the heartbeat
  waits for a tick within 30 s (six ticks). A stalled engine lock would stop the tick too, which is
  what the external service should see.
- **Last result is not persisted.** After a restart the screen says "no ping since the start" until
  the first send. Persisting it would add columns for a status that is rebuilt in one interval.
- **Credentials are refused, not stripped.** Spec 034 refuses them on write (as `public_url`
  does), so a saved URL never carries them; the export redacts them as a second line of defence.
- **The URL is not logged in full.** The ping address of most services is itself a secret (a path
  token), so logs and errors carry the scheme and host only.
- **Redirects are followed** (Go's default, up to 10). A redirect to a non-2xx page is a failure.
- **Interval bounds** of 30 s and 24 h are chosen to match common ping services; no service-
  specific rule is built in.
- **Off by default**, as the issue asks; no migration of existing installs changes behaviour.
- Out of scope: sending a body or a status payload, several URLs, signing the ping.
