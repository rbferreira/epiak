# Feature Specification: Presence History and Latency

**Feature Branch**: `presence-latency`

**Created**: 2026-11-15

**Status**: Draft

**Input**: GitHub issue #129, "Presence history and latency" (maintainer, 2026-10-17): "Per host,
a seven-day strip of online, idle and gone, each return marked. Round-trip time, jitter and TTL
trends from the ping checks Epiak already runs." The session that took the backlog narrowed it to
online and gone, round-trip time and jitter, and no new collection (see Assumptions).

**Decisions this spec builds on**: spec 002 (checks write `epiak_check_up` and
`epiak_check_latency_seconds`), spec 024 (charts and their queries), spec 026 (host chart layout),
ADR-0003 (rollups and resolutions), ADR-0009 (charts), ADR-0010 (the query API and the rule that
`avg_over_time` is exact over rollups), ADR-0014 and `docs/design/DESIGN.md` (the look). No new ADR:
nothing here is a structural decision, and nothing new is collected.

## The problem

A host page shows what a host reports (its package charts), but not whether it was reachable over
the last week, how often it dropped, or whether the link to it is getting slower or less steady.
The ping check already measures all of that every minute; the page does not show it.

## What changes

On the host page, for a host that has at least one enabled ping check, the Charts view gains a
**Presence** section above the package charts:

- a **strip** of the last seven days, one cell per clock hour, each cell online or gone (or no
  data), with each return to online marked;
- two charts of the ping checks' series over the page's period: **Round-trip time** (the answered
  pings) and **Jitter** (the standard deviation of the round-trip time).

Nothing is stored that is not stored today, and no API route is added: the section reads the
existing Prometheus-compatible query API, as every chart of the page does.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - See whether a host was reachable this week (Priority: P1)

An administrator opens a host that has a ping check and sees, at a glance, the hours of the last
seven days when it answered and the hours when it did not, and the moments it came back.

**Why this priority**: it is the reason the issue exists: "was it down, and when did it come back"
is the first question after an alert.

**Independent Test**: a host with ping data for three days, with a gone stretch of two hours on
the second day: the strip shows those two cells as gone, one return mark on the first online hour
after them, and the hours before the first sample as no data.

**Acceptance Scenarios**:

1. **Given** a host with an enabled ping check, **When** its page opens on the Charts view, **Then**
   the Presence section shows 168 cells, one per clock hour of the last seven days, the last one
   being the current hour.
2. **Given** an hour whose average `epiak_check_up` is at least 0.5, **Then** it is online; below
   0.5 it is gone; with no sample in the hour it is no data.
3. **Given** an online hour that follows a gone hour (with no data in between), **Then** it carries
   a return mark. The mark is also in the text summary, which counts the returns.
4. **Given** a host with no enabled ping check, **Then** the section is not shown at all.
5. **Given** the strip, **Then** its summary (online hours, gone hours, returns, no-data hours) is
   readable without colour, and each cell has a tooltip with its day and hour in the browser's time
   zone (or UTC when the viewer chose UTC).

### User Story 2 - See round-trip time and jitter over the page's period (Priority: P2)

Under the strip, two charts show the round-trip time of the answered pings and their jitter over
the period the page has selected, with the same resolution rules as every other chart.

**Acceptance Scenarios**:

1. **Given** a ping check with answered pings, **When** the page's period is 24 hours, **Then**
   the Round-trip time chart draws the answered pings' latency only (a failed ping's latency, which
   is the time it took to give up, is not drawn).
2. **Given** several ping checks on the host, **Then** each chart has one series per check, named
   by the check.
3. **Given** the Jitter chart, **Then** it draws, per step, the standard deviation of the latency
   over the step's window (the rate window the charts already use).

### User Story 3 - Nothing changes for hosts without ping (Priority: P1)

A host without a ping check, or a host whose ping data does not exist yet, keeps its page as it is:
no empty section, no new request beyond the existing ones.

## Requirements *(mandatory)*

- **FR-001**: The Presence section appears on a host page, in the Charts view, only when the host
  has at least one enabled check of type `ping`.
- **FR-002**: The strip covers the seven days ending at the current hour, one cell per clock hour
  (168 cells). Its series is `avg(avg_over_time(epiak_check_up{host, type="ping"}[1h]))` at a step
  of one hour, read through the existing query API.
- **FR-003**: An hour is online when the value is at least 0.5, gone when it is below 0.5, and
  no data when there is no value. A return is an online hour whose last earlier known hour was gone.
- **FR-004**: The strip is text-described: a summary of online hours, gone hours, returns and
  no-data hours; each cell has a tooltip with its time; the strip is a single image-like element with
  an accessible name carrying the summary, and its cells are not separately focusable.
- **FR-005**: The round-trip time chart reads `epiak_check_latency_seconds{host, type="ping"}` only
  where the same check's `epiak_check_up` is 1 at that time, so failed pings do not draw.
- **FR-006**: The jitter chart reads `stddev_over_time(epiak_check_latency_seconds{host,
  type="ping"}[$window])`. It includes failed pings, whose latency is the time they took to give up;
  this is stated in the guide.
- **FR-007**: Both charts follow the page's period and use the chart component of the page, with
  the host chart height; their series are named by check when there is more than one.
- **FR-008**: No new API route, no new series, no migration, no configuration key. The web-side
  pieces are a pure module (query building, hour states, summary), the section component, and the
  Host page's one line that renders it.
- **FR-009**: Texts in English and Brazilian Portuguese (UI catalog); the guide's host page section
  in both languages.
- **FR-010**: Round-trip time and jitter are not available for TTL: the ping check does not store a
  TTL today, and this spec does not add one. A TTL trend is a follow-up that needs the probe to read
  and store the reply's TTL first.

## Success Criteria

- **SC-001**: On a host with a ping check, the Presence section is visible on its Charts view with
  its strip and two charts; on a host without one, the page is unchanged
  (no section, no extra query).
- **SC-002**: The hour rule (FR-003) and the return rule are covered by unit tests with a fixed
  series, including a no-data gap between a gone and an online hour.
- **SC-003**: `npm run lint`, `npx vitest run`, `npm run build` and `npm run check` pass for the web
  app; `go build ./...` and the packages touched pass on the lab.

## Assumptions

Made without the maintainer, each easy to reverse:

1. **Narrowed to what is stored.** The issue names online, idle and gone; this spec does online and
   gone. "Idle" is the state of a host that is off on purpose (an On-demand guest or a stopped
   host), which the page already shows through its state word and maintenance; a strip state for it
   would need the maintenance history, a larger change. Left for a follow-up.
2. **TTL is left out.** The ping check (`internal/probe/ping.go`) does not read the reply's TTL and
   nothing stores it, so the issue's "no new collection" rule leaves it out (FR-010).
3. **Jitter is the standard deviation** of the round-trip time over the rate window, not RFC 3550's
   mean difference between consecutive packets: the latter needs a subquery over the whole period,
   which costs far more than the chart is worth at the 5-year period. Named as "Jitter" with this
   definition in the guide.
4. **Failed pings stay in jitter.** Their latency is the time to give up, which makes a bad link look
   jittery; filtering them out of a range-function series needs a subquery. The round-trip chart does
   filter them (FR-005), so the two differ on purpose and the guide says why.
5. **An hour is online at 0.5 or more** of its probes answering, averaged over the host's enabled
   ping checks. With the usual one-minute interval, one dropped probe in an hour does not make it
   gone.
6. **Clock hours, not a rolling hour**: the strip's end is the current clock hour, so each cell is
   a whole hour and its tooltip reads on the hour.
7. **Placement**: inside the Charts view, above the package charts, so it is seen with the charts it
   explains and disappears with `view=all`, which lists every metric. Not a new tab.
8. **No Pin / "Show on a panel"** on these charts: a pin needs a catalog chart definition, and the
   panel board (spec 024) takes package charts and expressions of the user's pins; neither is wanted
   for two charts that exist only on a host.
9. **Reads go through the existing query API** (`/prometheus/api/v1/query_range`, as the charts do),
   so the query limits, the access rules and the resolutions of ADR-0010 apply unchanged.
10. **Strip threshold and cell count are constants** of the web module, not settings.
