# Feature Specification: Threshold Backtest

**Feature Branch**: `threshold-backtest`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #114 "Threshold backtest" (maintainer, 2026-10-24, from SkyWalking): editing a
threshold shows how many incidents it would have opened over the last 30 days, against how many
it really opened.

**Decisions this spec builds on**: spec 002 (thresholds, incidents, `for` duration), spec 005
(package thresholds and host overrides), spec 006 (the threshold editing screen), spec 053 pairs
with the AIOps tuning suggestions (issue #65), which will read the same numbers. ADR-0003 (rollups:
old data is read at coarser resolutions). ADR-0005 (margins and hysteresis, which the estimate
reproduces). ADR-0010 (query limits). No new ADR: nothing here changes a decision.

## The problem

Changing a threshold's value or duration is a guess until the threshold runs. The maintainer wants
to see, while editing, what the new values would have done over the last month, next to what the
threshold actually did in that month.

## User Scenarios & Testing

### User Story 1 - See the estimate while editing a threshold (P1)

On the settings screen of thresholds (spec 006), a threshold's form has a value and a duration.
When the administrator changes either, the form shows, after a short pause:

- how many incidents the new values would have opened over the last 30 days, marked as an
  estimate;
- how many incidents this threshold really opened in those 30 days.

**Acceptance Scenarios**:

1. **Given** a threshold whose form is open, **When** the value or the duration changes, **Then**
   after about 300 ms of no change the screen asks the server for the estimate once, and shows the
   result. Every change in between does not send a request.
2. **Given** the estimate is loading or the request fails, **Then** the form still saves and the
   estimate line says so; it never blocks the form.
3. **Given** the new values equal the stored ones, **Then** the estimate equals the real count
   (within the resolution note below), which is the sanity check the screen is for.
4. **Given** the screen, **Then** the estimate says that it is an estimate, and that it is computed
   from the stored series at a 5-minute resolution: short breaches under five minutes may be counted
   differently from the evaluator.

### User Story 2 - A read-only route that computes the estimate (P1)

`GET /api/v1/thresholds/{id}/backtest?value=&for_s=[&margin=]` returns the estimate for the
threshold's expression with the given values, and the real count. It writes nothing and needs the
read permission. Bad values (not a number, negative duration, above one day) answer 400
`invalid_input`; an unknown threshold answers 404.

**Rule of the estimate.** The threshold's expression is run as a range query over the last 30 days
at a 5-minute step (rollups answer the older part, as for any range query). Each series is then
walked the way the evaluator walks it: a crossing that holds for at least `for_s` opens one
incident, and that incident stays open until the value is back past the margin. The count is the
number of incidents over all series.

The series are the ones the evaluator watches: a series of a host whose own override disables the
threshold is not counted, a host's own override values replace the new values for that host (as
they do in the evaluator), and a package threshold only counts the series of hosts that have the
package.

**The real count** is the number of incidents whose root is an object of this threshold
(`threshold:<id>/…`) and that opened in the same 30 days, leaving out merged ones.

### User Story 3 - Bounded cost (P1)

The route runs under the same query timeout and sample limit as every other query (the query
engine's limits). At most 300 series are walked; a larger answer says so with `series_truncated`
and the estimate counts the first 300 series only. The request is one range query, not one per
series.

## Requirements

- **FR-001** The route is read-only and listed in `specs/053-threshold-backtest/contracts/rest-api.yaml`.
- **FR-002** The estimate uses the same breach rule as the evaluator: the comparison and margin of
  the threshold (ADR-0005), its `for_s`, and the host's overrides.
- **FR-003** The screen sends at most one estimate request per pause of 300 ms, and shows the
  estimate and the real count in the user's language (en, pt-BR).
- **FR-004** Nothing about the threshold changes: the estimate is never stored.
- **FR-005** Existing behaviour does not change: the evaluator, the thresholds API and the stored
  values are untouched.

## Assumptions

- **The form is the settings screen (spec 006), not the per-host override form.** The issue says
  "editing a threshold"; the package's threshold is the thing with a history of 30 days. The host
  override form is left as it is; a later spec can add the same line there.
- **The estimate uses a 5-minute step, not the evaluator's 30-second tick.** One range query over
  30 days must stay cheap, and 30 days at 5 minutes is 8,640 points per series. A breach shorter
  than the step can be missed or stretched; the screen says the figure is an estimate.
- **Margin.** The route takes `margin` when given; otherwise it uses the threshold's stored margin,
  or the ADR-0005 default for the unit. The screen does not edit the margin, so the estimate follows
  the stored one.
- **Missing points end a breach.** A step with no sample breaks a run, as a series with no data
  closes an incident in the evaluator.
- **Real count = incidents rooted at the threshold, merged ones left out.** This matches how the
  insights screen counts (spec 008, FR-013): a merged incident counts inside the one it joined.
- **Series limit = 300.** Chosen so one request stays well under the query's sample limit at 30
  days and 5 minutes; no setting is added.
- **No new incident is opened, no notification is sent, no evaluator state changes.**
