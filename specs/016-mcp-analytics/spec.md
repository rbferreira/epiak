# Feature Specification: MCP Analytics Tools

**Feature Branch**: `016-mcp-analytics`

**Created**: 2026-11-13

**Status**: Draft

**Input**: Backlog item "MCP analytics tools": the native MCP server also exposes the Insights
aggregates and the context bundle ("which host woke me most this month?").

**Decisions this spec builds on**: spec 010 (the MCP server: tools that call the public API in
process with the client's own token; ADR-0016), spec 008 (the Insights endpoint and what each
number means). No new ADR: tools are added, no decision changes.

## What was already there

The backlog line predates spec 010. Of its two halves:

- **The context bundle is already a tool**: `get_incident_context` (spec 010). Nothing to add.
- **Insights is already a tool, but only as one lump**: `get_insights` returns the whole report
  (`GET /insights`) with `from`, `to` and `label`. It cannot ask for the breakdown by label
  (`label_key`) or filter by name (`search`), the object table is unbounded and unsorted by
  anything but incident count, and its description does not say how any number is measured. A
  question like "which host woke me most this month" gets the heatmap, the series and every
  object in one answer.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Ask the right slice of Insights (Priority: P1)

An assistant asked "which host woke me most this month?" calls one tool and gets a short table,
largest first, instead of the whole report.

**Independent Test**: seed incidents on three objects; `insights_by_object` with `limit: 2`
returns the two with most incidents and `total: 3`; with `sort: down` the order follows time down.

**Acceptance Scenarios**:

1. **Given** incidents over the period, **When** `insights_by_object` is called, **Then** it
   returns the object rows of the Insights screen's table, ordered by incidents by default, at
   most `limit` (default 10, at most 50) and the total.
2. **Given** `insights_overview`, `insights_reliability`, `insights_by_label` or `insights_noise`,
   **Then** each returns the range and that part of the same report the screen shows.
3. **Given** `label_key`, **Then** `insights_by_label` returns the breakdown by that key's values.

### User Story 2 - A model knows what the numbers mean (Priority: P1)

Each tool's description says what it measures and how (MTTR, MTTA, MTBF, fix did not hold, what
counts), in the Insights screen's own wording.

### Edge Cases

- A bad period, a label without `=`: the API's error comes back as the tool's error, unchanged.
- `limit` outside 1 to 50, an unknown `sort`, a missing `label_key`: refused naming the rule.
- A period with no incidents: empty rows, never `null`.

## Requirements *(mandatory)*

- **FR-001**: Five read tools, `insights_overview`, `insights_reliability`, `insights_by_object`,
  `insights_by_label`, `insights_noise`, each calling `GET /insights` with the client's token.
  Same permission as the existing read tools (a read token); listed for every token.
- **FR-002**: Parameters mirror the endpoint's: `from`, `to` (default the last 30 days) and
  `label` on all; `search` on `insights_by_object`; `label_key` on `insights_by_label`. The API
  validates them; the MCP layer adds only `limit` (1 to 50, default 10) and `sort`
  (incidents, down, recover, between, fix) on `insights_by_object`.
- **FR-003**: Answers are cuts of the endpoint's JSON, with its range, never recomputed. The
  heatmap (`by_weekday_hour`) is left out of the overview, and the per-bucket series of the label
  breakdown out of `insights_by_label`, as bulk a model does not need.
- **FR-004**: Descriptions carry the screen's definitions (time to recover, take, between
  failures, fix did not hold, taken, what counts, labels, noise).
- **FR-005**: `get_insights` keeps its behavior; its description points to the new tools.
- **FR-006**: The tool count is updated where stated (a read token lists 16, a read-write
  operator token 20), in the AI guide (English and Brazilian Portuguese) and the backlog.

## Success Criteria

- **SC-001**: "Which host woke me most" is one call whose answer is at most 50 rows.
- **SC-002**: A token without permission gets what the API says (`forbidden`, or the endpoint
  refusing a panel), not data.

## Assumptions

- **Five tools, not one with a `section`**: the existing tools are one per route with their own
  description; the sections differ in arguments (`sort`, `label_key`, `limit`), and a precise
  description per tool is what a model reads.
- **The endpoint has no limit or sort**, so the caps live in the tool: default 10, maximum 50
  (the knowledge tool's cap is also 50). Over the cap is an error, not a silent clamp.
- `tz` is not exposed: Epiak's zone applies, as for any API client that omits it.
- No API, route, screen, setting or migration change; `screens.json` is untouched (read routes only).
