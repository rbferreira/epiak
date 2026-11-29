# Feature Specification: Tuning Suggestions

**Feature Branch**: `057-tuning-suggestions`

**Created**: 2026-11-15

**Status**: Draft

**Input**: GitHub issue #65, "AIOps: tuning suggestions from incident history". The third item of
the AIOps idea. Items 1 and 5 are done (spec 010). This spec is the rules-only part: it works with no
AI provider configured.

**Decisions this spec builds on**: spec 002 (confirmation time, flapping, micro-outages, incident
roots), spec 008 (the Insights screen and its API conventions), ADR-0016 (AI is opt-in; nothing here
calls a model), `docs/design/DESIGN.md` (ADR-0014, the look).

**What this spec does not add**: no stored data and no migration. Suggestions are computed on each
request from incidents, checks, hosts and thresholds that already exist. Epiak never changes a
setting by itself: each suggestion links to the screen where the person changes it. Dismissing a
suggestion is not stored (see Assumptions). The threshold backtest and any threshold editing form
belong to another item and are not touched here.

## Clarifications

No maintainer session is open on this issue. The choices below are recorded in Assumptions.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A check that flaps gets a longer confirmation time (Priority: P1)

An administrator sees on Insights, under "Tuning suggestions", that the ping of `pve2` opened and
closed nine times in the last 30 days, six of them within 10 minutes. The suggestion reads: confirm
for 120 s instead of 60 s; it would have avoided 6 of the 9 incidents. A link opens the check's page,
where the person decides.

**Why this priority**: a flapping check is the most common source of noise, and the fix is one number.

**Independent Test**: a lab history with a known set of short, long and flapping incidents on one
check produces one suggestion with the exact proposed value and the exact avoided count, computed by
hand from the rules below.

**Acceptance Scenarios**:

1. **Given** a check with at least one flapping incident (state changes while unstable) in the
   window, **Then** the suggestion for it proposes a longer confirmation time (rule R2) and counts
   the incidents it would have avoided (rule R3).
2. **Given** a check with three or more short incidents and micro-outage incidents in the window,
   **Then** it gets the same suggestion, even without a flapping incident.
3. **Given** the suggestion, **Then** it links to the check's page, and the screen states the current
   value, the proposed value and the measure in one sentence.

---

### User Story 2 - A threshold that opens short incidents gets a longer duration (Priority: P1)

A threshold on memory use opened eight incidents in 30 days, each gone within minutes. The
suggestion proposes a longer "for" duration and counts how many of the eight it would have absorbed.
A threshold that already has a long duration gets a suggestion on its value instead, with no avoided
count: the incidents do not record the metric values, so that effect is for the threshold backtest to
show.

**Why this priority**: threshold noise is the other common complaint, and the same screen should
answer it.

**Independent Test**: lab incidents on one threshold series, with known durations, produce the
proposed duration and avoided count computed by hand from R5 to R7.

**Acceptance Scenarios**:

1. **Given** a threshold with three or more short incidents in the window and a duration under 15
   minutes, **Then** the suggestion proposes a longer duration and counts the avoided incidents (R6).
2. **Given** a threshold with three or more short incidents and a duration of 15 minutes or more,
   **Then** the suggestion proposes a value moved 10% further from the breach, with no avoided count.
3. **Given** a threshold that is disabled, **Then** it gets no suggestion.

---

### User Story 3 - Quiet objects produce no suggestion (Priority: P2)

A check at a 10-second interval that never failed in 30 days, or failed once for a minute, gets no
suggestion. A check that already waits 600 seconds to confirm gets none either. The section says
plainly when there is nothing to suggest, so an empty list is not mistaken for a broken page.

**Why this priority**: a suggestion list full of noise teaches people to ignore it.

**Independent Test**: a lab with quiet checks and thresholds produces an empty list and the empty
sentence, and no API field is missing.

**Acceptance Scenarios**:

1. **Given** no incident in the window on an object, **Then** the object gets no suggestion.
2. **Given** a suggestion whose avoided count would be zero, **Then** it is not listed.
3. **Given** no suggestion at all, **Then** the screen says that nothing needs tuning in the period
   and names the rule window.

---

### Edge Cases

- An incident still open: not counted as short (its duration is not known yet), but counted as a
  flapping incident if it flapped.
- A merged, removed, disabled or maintenance-resolved incident: not counted (only `recovered`
  resolutions count).
- Incidents opened during maintenance: not counted, as spec 002 excludes them from flapping.
- A host whose ping check is missing (`host_check_id` empty): its incidents produce no suggestion.
- A check deleted since the incident: its incidents are not counted (no current check to tune).
- A threshold series whose incidents are on a threshold that no longer exists: not counted.
- A disabled check, host ping or threshold: no suggestion, whatever its history (the setting is
  off, so there is nothing to tune).

## Requirements *(mandatory)*

- **FR-001**: The suggestions are computed from the incident history of the last 30 days ending now
  (the window), and nothing else is stored. There is no database migration.
- **FR-002**: Epiak does not change any setting. Each suggestion carries a link to the page where the
  setting is changed.
- **FR-003**: The rules run without any AI provider. The endpoint makes no model call.
- **FR-004**: The endpoint is read-only, `GET /insights/tuning`, readable by every role that can read
  Insights, and not by a panel session, as for `/insights`.
- **FR-005**: The response carries the rule constants it used, so the screen can state them.
- **FR-006**: The section appears at the foot of the Insights Overview tab, in the same visual system
  as the rest of the screen (DESIGN.md: tokens only, square corners, colour only where it means
  something). Text is translated (`en`, `pt-BR`); the server returns data, not sentences.
- **FR-007**: Counts are whole numbers and times are whole seconds. A threshold value keeps its unit
  and is rounded to two decimals.

### Rules

- **R1 Short incident.** An incident of an object (its own root, not its micro-outage root) that
  opened in the window, is resolved with resolution `recovered`, and lasted from opening to resolution
  in at most **10 minutes** (`short_s = 600`). Micro-outage incidents (root suffix `/blips`) are
  counted separately and are short by definition.
- **R2 Confirmation suggestion (checks, and hosts through their ping check).** Applies to an object
  when it has at least one flapping incident in the window (an incident with recorded state changes,
  as spec 002 defines them), or at least **3** short incidents plus micro-outage incidents together.
  Proposed confirmation time = `min(max(2 × current, 120), 600)` seconds. No suggestion when the
  current value is already 600 or more.
- **R3 Avoided incidents (confirmation).** An incident of the object, resolved and recovered, counts as
  avoided when its failure would have been shorter than the proposed confirmation time:
  `(resolved − opened) + current_confirm_s < proposed_s`. The suggestion is listed only when at least
  one incident is avoided. This is an estimate: it assumes the failure began at the first failing
  result, and does not replay the metric values.
- **R4 Host ping.** An incident on a host (`host:<name>`) is tuned through the host's ping check
  (`hosts.host_check_id`). No ping check, no suggestion.
- **R5 Threshold trigger.** A threshold series (incidents on `threshold:<id>/...`) with at least **3**
  short incidents in the window gets a suggestion. Disabled thresholds get none.
- **R6 Threshold duration.** When the threshold's `for` duration is under **900 s**, the suggestion
  proposes `min(max(2 × for_s, 300), 900)` seconds. Avoided incidents: those whose
  `(resolved − opened) + for_s < proposed`.
- **R7 Threshold value.** When the `for` duration is 900 s or more, the suggestion proposes the value
  moved 10% away from the breach: `value × 1.10` for operator `>`, `value × 0.90` for `<`. The avoided
  count is not given (`null`). A proposed value equal to the current one is not listed.
- **R8 Nothing else.** A check that never failed in the window gets nothing, whatever its interval.
  A suggestion with zero avoided incidents is not listed. The list is ordered by avoided incidents,
  then by the number of incidents, descending; the top 10 are returned.

## Success Criteria *(mandatory)*

- **SC-001**: For the lab history of the quickstart, every suggestion and count matches a hand
  calculation from R1 to R8.
- **SC-002**: A quiet lab (no short incidents, no flapping) returns an empty list in under 100 ms
  on a history of 5,000 incidents.
- **SC-003**: No setting changes: the database is byte-identical before and after the request, and
  the endpoint makes no outbound call.

## Assumptions

- **Window and constants.** 30 days, 10 minutes, 3 incidents, the 120/600 s and 300/900 s bounds, the
  10% value step and the top 10 are fixed in this spec, not user settings. They can be made settings
  later if people ask.
- **Dismissal is not stored.** The issue does not ask for it, and no existing table fits. A dismissed
  suggestion would come back in the next request. If the maintainer wants dismissals, that is a
  new table and a migration, and a separate decision.
- **Targets are out of scope.** Collection targets (`target:<name>`) also have a confirmation time.
  They are not suggested here; the rules would be the same and can be added with a test.
- **Link targets.** Checks link to `/checks/:id`, hosts' ping checks to the same page, and thresholds
  to `/settings/thresholds`. The per-threshold anchor is not known; the link goes to the list.
- **Estimate, not replay.** Avoided counts come from the incident timeline, not from re-running the
  checks. The threshold backtest item is where a value change is shown exactly.
- **AI.** No model is involved. The AI proposals in the issue (its "rules for every AI item") do not
  apply to this rules-only part.
