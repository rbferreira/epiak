# Feature Specification: Epiak from the Inside

**Feature Branch**: `018-epiak-inside`

**Created**: 2026-11-13

**Status**: Draft

**Input**: Backlog item "Epiak from the inside": a page with Epiak's own memory, CPU, active
series, check scheduler lag and query latency, each against the budget of ADR-0011.

**Decisions this spec builds on**: ADR-0011 (the budgets per profile), ADR-0014 and
`docs/design/DESIGN.md` (look), spec 002 (self-monitoring: the built-in `epiak` target collects
Epiak's own registry every 60 s and stores it like any series), spec 006 (every setting has a
screen). No new ADR.

## The problem

ADR-0011 says "lightweight" is measured and gives limits per profile, and Epiak already stores
its own metrics. Nothing shows them against those limits. To learn whether the server is healthy
for its machine, an administrator must know the metric names and write PromQL. The page puts the
answer in one place: each figure now, the limit it answers to, and its history.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Is Epiak within its budget? (Priority: P1)

An administrator opens Settings, then "Epiak itself". For memory, CPU, active series, check
scheduler lag, query latency, storage size and connected agents they see the current value; where
a limit exists, a plain meter with the limit marked, and color only when the value is past it.

**Independent Test**: unit test of the over-budget state in the UI; API test of the endpoint with
values under and over the budget.

**Acceptance Scenarios**:

1. **Given** memory under its limit, **Then** the meter is gray and nothing is called out.
2. **Given** memory over its limit, **Then** the value and the meter take the medium color
   (DESIGN.md §2, as the ring gauge) and the words say "over budget".
3. **Given** a figure with no budget (scheduler lag, agents connected), **Then** it shows the
   value and the history, and no meter.
4. **Given** a figure with no data yet (a fresh start), **Then** it shows an em dash, never zero.

### User Story 2 - How has it behaved? (Priority: P2)

Under each meter, the history over a range chosen with the usual range picker, drawn by the
existing chart with the limit as the dashed line.

## Requirements

- **FR-001** `GET /api/v1/status/inside` returns the profile and, for each measure, its id, unit,
  current value (or null), budget (or null), the source of the budget, whether it is over, and
  the PromQL of its history. Readable by every role that reads `GET /status`; a panel session
  cannot call it. It writes nothing.
- **FR-002** The budgets are defined once, in Go (`internal/selfmon`), from ADR-0011. The UI holds
  no number.
- **FR-003** Current values come from the series Epiak stores about itself (the ones the history
  draws), plus the storage size read from the storage as `GET /status` does.
- **FR-004** Three measurements are added to the registry because nothing measured them:
  `epiak_check_scheduler_lag_seconds` (a histogram: how long after its due time a scheduled check
  started), `epiak_query_duration_seconds` (a histogram: time a query waited for a slot and ran)
  and `epiak_agents_connected` (a gauge read when scraped). Each costs one atomic add per event,
  no allocation (ADR-0011, Principle II).
- **FR-005** The screen is under Settings, listed for administrators; text in English and
  Brazilian Portuguese; guide in both.
- **FR-006** No migration, no stored configuration, no write.

## Assumptions

Made without the maintainer, who could not be asked.

- **Profile.** Epiak does not know which profile it runs on and no setting says so. The page
  assumes **Standard** (500 hosts, 2 vCPU, 2 GB) and says so (`profile_assumed: true`). The Small
  budgets are in the same table, ready for a setting.
- **Memory**: the budget is the profile's peak RSS limit (1.5 GiB standard, 384 MiB small).
- **CPU**: ADR-0011's 25% of one vCPU is for "ingestion and checks only". The page compares the
  whole process (5-minute average of `process_cpu_seconds_total`) with it, the stricter reading.
- **Storage size**: the budget is the five-year disk limit (30 GB standard, 6 GB small, decimal).
  It is a ceiling for five years, so the current size can sit under it for a long time. The
  history is raw data and write-ahead log only (the archive's size is not a stored series); the
  hint says so.
- **Active series**: ADR-0011 has no limit, but states the measure it was made on: about 108,000
  series for 500 hosts with Essential. The budget is derived: 216 series per host, so 108,000
  standard and 10,800 small (source `derived`).
- **Query latency**: ADR-0011 limits whole pages (host page over 24 h, p95 500 ms). The page
  measures one query, and a page runs several, so 500 ms for the 95th percentile of one query is a
  loose ceiling (source `derived`). The percentile is over 5 minutes.
- **Scheduler lag and agents connected**: ADR-0011 has no limit for either. No meter, no color;
  the lag is the 95th percentile over 5 minutes.
- Read access is `PermRead`, like `GET /status`; the Settings entry is listed for administrators
  only, as the page is administrator-facing.
- Query latency includes Epiak's own evaluations (thresholds, availability): they use the same
  engine and slots.

## Success Criteria

- **SC-001** An over-budget value is the only thing on the page that has color.
- **SC-002** The endpoint does nothing when nobody opens the page: no timer, no cache.
