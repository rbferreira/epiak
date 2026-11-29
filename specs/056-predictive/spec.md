# Feature Specification: Predictive Alerts, Only When Imminent

**Feature Branch**: `predictive`

**Created**: 2026-11-15

**Status**: Draft

**Input**: GitHub issue #68 "Predictive alerts, only when imminent. Panel only." The intent, from
`docs/what-makes-epiak-different.md`: "Disk full in ~6 days", computed by Epiak instead of a
hand-written rule, shown only when the problem is truly close, in the panel, never as a page.

**Decisions this spec builds on**: ADR-0005 (alerting: predictive alerts fire only when imminent and
appear in the panel only; they are never notified), spec 002 (thresholds, incidents), spec 005
(monitoring packages: `filesystem_used` ships for Linux and Windows), spec 031 (host metrics). No new
ADR: nothing here changes a decision.

## The problem

A disk that fills in six days is a known problem with a known date. Today Epiak only says it when the
disk is already past its threshold, which is too late to act calmly. The maintainer wants the date
shown, but never as an incident and never as a notification: a prediction is not an outage.

## User Scenarios & Testing

### User Story 1 - See when a filesystem will reach its threshold (P1)

**Acceptance Scenarios**:

1. **Given** a host whose root filesystem is at 80 % and rising steadily by 2 points a day, **When**
   the forecast runs, **Then** the host's page shows a line "/ reaches 90 % in about 5 days" (the
   threshold is the package's `filesystem_used` value, currently 90 %).
2. **Given** the same host's overview, **Then** a small "Forecast" list shows the same entry, with
   the host name, the mountpoint and the date. The list is absent when there is nothing imminent.
3. **Given** a prediction further away than the horizon (7 days), **Then** nothing is shown.

### User Story 2 - Predictions never disturb (P1)

**Acceptance Scenarios**:

1. **Given** an imminent prediction, **Then** no incident is opened, no incident changes, and no
   notification is sent (Telegram, webhook, anything). The forecast package does not import the
   incident or notification packages; a test asserts it.
2. **Given** a filesystem already past its threshold, **Then** no prediction is shown for it: the
   incident is the statement, the forecast is not repeated.
3. **Given** a disabled host (spec 020) or a renamed host's old name (spec 036), **Then** no
   prediction is shown for it.

### User Story 3 - Only sound fits (P1)

A prediction is shown only when the data supports a straight line. Disks that sawtooth (logs rotate,
caches are cleared) or barely move must not produce dates.

## Rules (the fit)

For each series of a watched threshold (see Scope), over the last 24 hours, sampled every 15 minutes
(`used %` as the threshold's own expression computes it):

1. **Coverage**: at least 24 samples, spanning at least 18 hours of the 24-hour window.
2. **Fresh**: the newest sample is at most 30 minutes old.
3. **Below**: the current value is below the threshold. At or above it, nothing is predicted.
4. **Rising**: the least-squares slope is at least 0.1 percentage points per day. Flat or falling
   series are skipped.
5. **Straight enough**: the coefficient of determination R² of the least-squares line is at least
   0.8. A noisy or sawtooth series is skipped, deliberately.
6. **Imminent**: the crossing time (where the line reaches the threshold) is after now and at most 7
   days from now. The horizon is a constant of this spec (7 days), not a setting.

The fit is ordinary least squares over (time in hours, value), computed in Go over the samples
returned by the query engine. Nothing is extrapolated beyond the 7-day horizon.

## Scope

- **Watched**: the `filesystem_used` threshold of the `linux` and `windows` packages, one forecast per
  series (host and mountpoint or volume). Memory and other thresholds are not in v1: their shape
  (`memory_available` is a "below" threshold) needs its own rule and a fit that was not measured yet.
- **Threshold value**: the package's current value of the threshold (the user's adjusted package
  value). A host's own per-host override is not used by the forecast (see Assumptions).
- **Network filesystems** are excluded by the threshold's own expression, as on the alert.

## Requirements

- **FR-001** The server computes the forecasts every 15 minutes, in the background, and keeps them in
  memory. Nothing is stored in the database; the first computation runs at start.
- **FR-002** Cost is bounded: one range query per watched threshold per run, over 24 hours at a
  15-minute step (at most 97 points per series), under the query engine's existing limits; at most
  200 forecasts are returned, nearest first.
- **FR-003** `GET /forecasts` returns the current forecasts, read-only, optionally filtered by
  `host`. Any role that can read the host may call it; a panel session may call it (the overview
  uses it).
- **FR-004** The host's page shows the forecasts of its own filesystems as one line each in the
  header facts; the overview shows a "Forecast" list when there is at least one entry.
- **FR-005** Texts come from the UI catalogs (`en` and `pt-BR`) with plural forms. The duration is
  rounded: under 1 day "in less than a day", otherwise "about N days".
- **FR-006** Forecasts never open, change or close incidents, never notify, and never appear in
  Insights, the incident list or the alert counters.
- **FR-007** With no monitoring package applied, or with no filesystem data, the endpoint returns an
  empty list and the screens show nothing.

## Assumptions

- The threshold value is the package-level value. A host's override of the threshold is ignored by
  the forecast, so a host with a stricter own limit may see a date later than its alert. Recorded
  here for the maintainer to decide later.
- "Full" in the issue's example means reaching the alert threshold (90 % by default), not 100 %: the
  alert is what the user acts on. The text names the threshold so it is never a false "full".
- The horizon is 7 days; the rules are fixed constants for v1 and are not settings.
- In-memory results mean a restart delays predictions by up to one run (15 minutes, computed at
  start). Acceptable for a panel-only feature.
- Memory is not implemented in v1 (see Scope).

## Success criteria

- SC-001 Synthetic series in tests: a steady rise yields the expected crossing time within a
  tolerance; sawtooth, flat, falling, stale, short and already-over series yield nothing.
- SC-002 A test asserts the forecast package does not import `incident`, `notify` or any notifier.
- SC-003 The endpoint is in `contracts/rest-api.yaml` and the contract test passes.
