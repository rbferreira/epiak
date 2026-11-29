# Feature Specification: Events and Baseline on Charts

**Feature Branch**: `chart-events-baseline`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #112 (events on charts) and #113 (baseline band on charts), both from the
maintainer, 2026-10-24, taken from SkyWalking.

**Decisions this spec builds on**: ADR-0003 (rollups keep min and max, so `min_over_time` and
`max_over_time` are exact at any age), ADR-0009 (uPlot), ADR-0010 (PromQL), ADR-0014 and
`docs/design/DESIGN.md` (tokens only, square corners, color only on what is open), spec 002
(incidents, maintenance windows), spec 003 (actions, agent updates), spec 027 (incident timeline).
No new ADR and no migration: everything drawn already exists in the database.

## User Scenarios & Testing

### User Story 1 - See what happened to the host on its charts (P1)

A line that jumps at 03:12 says nothing until the maintainer remembers that at 03:10 an agent
update ran. On a host's or a check's charts, a toggle **Events** draws marks for what happened to
that object, each with a hover label.

**Acceptance Scenarios**:

1. **Given** a host page, **When** Events is turned on, **Then** every chart of the page shows,
   inside its range, a thin vertical mark for: an incident opened, an incident resolved, an action
   run on the host, an agent update, and (administrators only, the audit log being theirs) a
   configuration change of the host; and a shaded stretch for a maintenance window.
2. **Given** the cursor over a mark (or a tap on it), **Then** a small label says what it was, when,
   and by whom when someone did it ("Incident 14 opened, high", "Action restart-nginx run by alex,
   done", "Agent updated 0.0.13 to 0.0.14", "Maintenance, 02:00 to 04:00").
3. **Given** Events is off (the default), **Then** the chart is drawn exactly as today and the page
   makes no request for events.
4. **Given** a check's page, **Then** the same, for the events of that check (its incidents and its
   maintenance windows).
5. **Given** a read-only viewer, **Then** the marks they may see appear; marks that come from the
   audit log are left out, with no error.
6. **Given** the choice, **When** the person leaves and comes back, **Then** it is as they left it
   (a per-browser preference, shared by all charts).

### User Story 2 - The normal range behind the line (P1)

**Acceptance Scenarios**:

1. **Given** a chart of up to three lines and a period of up to 14 days, **Then** a **Baseline**
   toggle is offered on that chart, off by default, and per chart.
2. **When** it is on, **Then** a shaded band in the line's color is drawn behind it: for each hour
   of the week, the band runs from the usual lowest to the usual highest value that line had in the
   same hour of the week over the four weeks before the period.
3. **Given** an hour of the week with fewer than two weeks of data, **Then** no band is drawn there.
4. **Given** a host too young to have two weeks, **Then** the chart is drawn without a band and a
   short note says why (no error).
5. **Given** a reference line (a capacity) or a chart of more than three lines or a period over 14
   days, **Then** no baseline is offered, so the chart never gets a muddy layer.
6. **Given** Baseline is off, **Then** nothing changes and no baseline query is made.

### Out of scope

- Thresholds against the baseline ("above for 3 of 5 minutes") and anomaly detection: the later
  steps named in #113.
- A public endpoint for CI to mark deploys, and feeding the probable cause: the last paragraph of
  #112, a separate item.
- Reboots and guest migrations as marks: the data is not recorded as events today (a reboot is
  visible as the uptime chart's drop). Not invented here.
- Marks on the overview chart, the incident page, My charts, panels and Explore: the toggles are
  offered where an object is named (a host's and a check's page). The component accepts the same
  props anywhere else later.

## Requirements

- **FR-001** `GET /chart-events?object=<key>&from=&to=` (read permission) returns the events of an
  object in the range, oldest first, at most 500. `object` is `host:<name>` or `check:<id>`; for a
  host the agent's key `agent:<name>` is included. `from` and `to` are RFC 3339 and `to - from` is
  at most 400 days.
- **FR-002** Event kinds: `incident_opened`, `incident_resolved` (from the incidents whose root or
  impact is the object), `maintenance` (a stretch, with `until`), `action_run` (host only),
  `agent_update` (host only), `config_change` (audit log; administrators only; host and check).
- **FR-003** Maintenance stretches are the windows of the object that overlap the range: a
  switch or one-off window as stored, a recurring one expanded into its runs. A deleted window leaves
  no history (assumption A3).
- **FR-004** The label is composed by the UI from `kind` and `detail`, translated (en, pt-BR); the
  server sends no sentence.
- **FR-005** Baseline: for each non-reference series, two range queries over the four weeks before
  the period, at one-hour steps, `min_over_time((E)[1h:5m])` and `max_over_time((E)[1h:5m])`, with `$window` inside E set to 15 minutes (an hourly window would smooth the rates until lowest and highest are equal; checked on production 2026-11-15);
  per hour of the week (UTC), the band is the mean of the weekly minima to the mean of the weekly
  maxima. Pure function in `charts/baseline.ts`, tested.
- **FR-006** Both toggles are keyboard operable buttons with `aria-pressed`; marks have a text
  alternative in the chart's spoken summary ("3 events in this period").
- **FR-007** Drawing uses tokens only: marks in `--state-down` (opened), `--state-up` (resolved),
  `--muted` (the rest); maintenance in `--state-maintenance` at low alpha; the baseline in the
  series color at 12% alpha.

## Assumptions

Written for the maintainer, who could not be asked.

- **A1** "Normal range" = mean of the weekly minima to mean of the weekly maxima, over four weeks.
  Min and max over four weeks would be widened by one bad night; the mean of the weekly extremes
  keeps the usual swing. Four weeks, two needed: a month is the horizon of the issue's "weekly".
- **A2** Hours of the week are counted in UTC. The rollups are aligned to UTC (ADR-0003); a
  daylight-saving change moves the picture by one hour for part of the period, accepted.
- **A3** Past occurrences of recurring windows are derived from the window's current definition, so
  editing a window rewrites its past, and a deleted one is gone. Recording occurrences would need a
  table: left for when someone asks.
- **A4** The events toggle is a per-browser preference (localStorage) shared by the charts; the
  baseline toggle is per chart and not remembered, because it costs two queries over four weeks.
- **A5** Config-change marks use `host.update`, `check.update`, `host.renamed` and
  `threshold.*` audit entries whose object is the one shown; they are for administrators because the
  audit log is (`/audit` is admin-only).
- **A6** Where several lines share a chart the band is drawn per line (up to three); the mark
  layer is drawn above the lines, the band below.
