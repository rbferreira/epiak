# Research: Insights

Every figure of the spec is checked here against what spec 002 stores, and each choice the spec left
open is settled. Nothing needs new storage (SC-005).

## R1. Where the figures are computed

**Decision**: a new package `internal/insights` with one entry point,
`Compute(ctx, db, objects, Params) (Report, error)`. It reads incident rows of the window and of the
previous window in one query, plus counts of impacts and deliveries, and computes everything in
memory in one pass per section. The API handler only parses parameters and writes JSON.

**Rationale**: the data is small. At the target scale an installation opens on the order of tens of
incidents a day; five years is tens of thousands of rows, a few megabytes in memory for the
duration of one request. SQL aggregation of percentiles, gaps between openings and "re-opened within
24 hours" is awkward in SQLite and would hide the counting rules of FR-013 in queries; Go code with
table tests keeps every rule visible and testable against a hand count (SC-001).

**Alternatives considered**: SQL aggregation (rejected: percentiles and re-open pairs need window
functions per root, hard to read and to test); a precomputed daily table (rejected: new stored data,
against SC-005, and a cache to keep right when an incident is merged or resolved late).

## R2. Which incidents count, and how each figure maps to stored columns

`incidents` (spec 002 data model) carries everything. An incident **counts** when it is not
`resolution = 'merged'` (FR-013: a merged incident counts once, inside the incident it joined).

| Figure | From |
|---|---|
| opened in the period | `opened_at` in [from, to) |
| resolved in the period | `resolved_at` in [from, to) |
| open now | `state != 'resolved'` (independent of the period) |
| time to recover | `resolved_at - opened_at`, for counted incidents resolved in the period with `resolution = 'recovered'` |
| time to take | `acknowledged_at - opened_at`, for counted incidents opened in the period with `notified = 1` and `acknowledged_at` set |
| share taken | of counted incidents opened in the period with `notified = 1`, those with `acknowledged_at` set |
| time between failures | gaps between consecutive `opened_at` of the same `root`, both inside the period |
| fix did not hold | of counted incidents resolved in the period with `resolution = 'recovered'` **and `resolved_at` at least 24 h before the smaller of the period's end and now** (a younger recovery has had no time to fail again, so it is in neither side of the ratio), those whose `root` has another counted incident with `opened_at` in (`resolved_at`, `resolved_at` + 24 h] |
| total time down (per object) | sum over the object's counted incidents of their overlap with the period, open ones up to now |

`resolution` values `removed` and `no_data` are left out of recovery, between-failure and "fix did
not hold" figures (FR-013); they still count as opened.

## R3. Noise avoided from stored data

| Figure | From |
|---|---|
| objects that joined an incident | rows of `incident_impacts` whose incident counts and was opened in the period |
| state changes folded | sum of `incidents.changes` over counted incidents opened in the period with `changes > 0` (an incident that was unstable at any time) |
| short failures folded | root keys ending in `/blips` opened in the period; the count is the first number of the reason `@blips|N|W` the engine writes (`internal/incident/engine.go`, `blip`) |
| recorded during maintenance, not notified | counted incidents opened in the period with `notified = 0`, `severity != 'info'` and not open now in maintenance |
| messages sent | `deliveries` with `state = 'sent'`, `incident_id` not null, `event != 'test'`, `sent_at` in the period |

The maintenance figure relies on how the engine announces (`announce` in
`internal/incident/engine.go`): an opening is always notified unless the incident is in maintenance or
of severity Info, and an incident still failing when maintenance ends is notified then (FR-021 of
spec 002), which sets `notified = 1`. So a non-Info incident that was never notified was silenced by
maintenance. A test in `internal/insights` pins this against the engine: an incident opened in
maintenance and resolved inside it is counted; one that outlived the window is not.

The short-failure count is "at least N": the reason holds the count when the incident last updated it.
The definition shown on screen says so.

## R4. Time zone of buckets

**Decision**: the API takes `tz`: `local` (the default, Epiak's configured time zone,
`settings.timezone` of spec 002), `utc`, or an IANA zone name. The UI sends `utc` when the user's UTC
switch is on, and otherwise the browser's own zone (`Intl.DateTimeFormat().resolvedOptions().timeZone`),
because every other time on screen is in the browser's zone (spec 004, `components/Time.tsx`). So
Insights follows "the time setting the rest of the UI uses" (FR-003).

**Rationale**: the public API stays independent of who calls it (a token has no preference), and a
reader in another zone than the server's still sees their own hours of the day.

## R5. Percentiles

**Decision**: nearest-rank percentile on the sorted samples: the median is the value at rank
⌈0.5·n⌉, the 90th percentile at ⌈0.9·n⌉. With no sample, the statistic is null and the screen shows
"—".

**Rationale**: nearest-rank returns a duration that really happened, which is easier to explain on
screen ("9 out of 10 recovered within this") than an interpolated one.

## R6. Previous period

**Decision**: the window of the same length immediately before `from`. "No comparison" (a null
previous value) when that window starts before the oldest incident kept, or before the retention
limit (ADR-0007), whichever is later.

## R7. Objects, names and labels

**Decision**: an incident's object is its `root`, displayed with `root_name` of its latest incident.
Its host is read from the inventory tables as they are now (`hosts`, `checks`, `targets`,
`thresholds`), by kind of key:

| Key | Host |
|---|---|
| `host:<name>`, `agent:<name>` | the name |
| `check:<id>`, with `/notice` or `/blips` | the check's host, if any |
| `target:<name>` | the target's host, if attached |
| `threshold:<id>/<hash>` | the second part of the incident's display name, when it is a known host: the series' host is kept nowhere else (`thresholds.displayName`) |
| `epiak:…` | none |

Labels are that host's current labels. An object whose key no longer resolves (host, check, target
or threshold deleted) is marked removed. Objects without a host fall in the "no label" row.
`inventory.Store.Nodes` was considered and rejected: it leaves out disabled checks, targets and
threshold series, which past incidents still name.

The search and the label filter of FR-014 apply to objects: the search matches the display name as
the overview does (case-insensitive substring), the label filter `key=value` matches the object's
host labels. A filtered request counts only incidents whose root matches; noise avoided and messages
sent are filtered by the same root.

**Rationale**: the same matching as the overview's `filtered` (`web/app/src/routes/overview-data.ts`),
so a filter means the same thing on both screens.

## R8. Buckets

**Decision**: hourly buckets when `to - from` ≤ 48 h, daily otherwise (FR-003). A bucket key is the
local date `YYYY-MM-DD` or `YYYY-MM-DDTHH:00` in the request's zone. Every bucket of the period is
returned, so empty days are zeros for counts and nulls for durations (the trend line breaks).

## R9. The By label section is computed only when asked

**Decision**: the response always carries `label_keys` (every label key present on the objects of
the period). The `by_label` section is present only when the request names `label_key`, so a request
pays for the breakdown it looks at.

## R10. UI

**Decision**: a route `/insights` in the navigation, between Incidents and Availability. Four tabs
with the existing `Segmented` control; the period with the existing `RangePicker` presets mapped to
FR-001; search and label inputs as on the overview; period, filter, tab and label key in the URL
query (FR-014). Charts as small inline SVG drawn by the screen itself: bars for counts, lines for
durations, a null breaking a line. The existing uPlot `Chart` component was considered and set
aside: it is built around PromQL queries and time axes, while these charts are a few dozen buckets
or categories (hours, weekdays) from one response. Series colors from the chart tokens, never
severity colors (FR-017); the open-now count is the only number in a severity color, and only when
something is open. Changes from the previous period in `--muted` text with a direction word. CSV
built in the browser from the same response, as the availability report does
(`web/app/src/routes/Availability.tsx`).

## R11. Performance and budget

**Decision**: no cache (the backlog's query result cache waits for the benchmark). The ADR-0011
benchmark gains five years of synthetic incidents (about 20 a day for 500 hosts, 36 500 rows) and one
Insights request per browsing user per minute, for 30 days, 12 months and five years. SC-002 is
checked there: first response under 2 s, a tab or label key change under 1 s, on the small profile.

The query reads `incidents` by `opened_at` (indexed, `incidents_opened`) and by `resolved_at`. A
resolved-in-the-period read without an index scans the table; at 36 500 rows that is a few
milliseconds, so no index is added unless the benchmark says otherwise (no migration in this spec).

## R12. Translations

All labels and the definition sentences go into `web/app/src/locales/{en,pt-BR}.json` under
`insights.*`. The API returns numbers and keys only; no sentence comes from the server.
