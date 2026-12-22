# Feature Specification: Recovery Confirmation

**Feature Branch**: `014-recovery-confirmation`

**Created**: 2026-11-13

**Status**: Draft

**Input**: Backlog item "Recovery confirmation": a check must pass for a set time before its
incident closes, the mirror of the confirmation time that opens it. Off by default.

**Decisions this spec builds on**: ADR-0005 (the incident engine, confirmation time, flapping,
dependencies); spec 002 (checks, incidents, `confirm_s`, `ReleaseS`); spec 006 (everything is
editable on a screen). No new ADR: one more optional number on a check, no change of decision.

## The problem

A check opens an incident only after it has failed for its confirmation time (`confirm_s`), so a
single bad result is not an outage. The other side has no such guard: the first passing result
closes the incident and sends "resolved". A service that comes back for one probe and fails again
produces a resolved message, then a new incident, then another. Flapping detection softens this
(it takes four changes in 30 minutes) but does not stop the first false "resolved".

## User Scenarios & Testing *(mandatory)*

### User Story 1 - An incident closes only after a steady recovery (Priority: P1)

An administrator sets "Up for" to 120 seconds on a check. When the check's failure ends, its
incident stays open. If the check keeps passing for 120 seconds the incident closes, the
timeline says it closed after 120 seconds of passing, and one "resolved" notification is sent.
If the check fails again inside the window the count starts over and nothing is sent.

**Independent Test**: engine tests with the fake clock (see tasks); the form field and the API.

**Acceptance Scenarios**:

1. **Given** an open incident on a check with a recovery time of 120 s, **When** the check
   passes, **Then** the incident stays open, and the object still shows as down.
2. **Given** that, **When** it has passed for 120 s with no failure in between, **Then** the
   incident closes, its timeline reads "Resolved after 120 s of passing", and exactly one
   resolved notification is queued, at that moment.
3. **Given** that, **When** a failure arrives inside the window, **Then** the window is cleared
   (the same outage goes on: no new incident, no notification), and a later pass starts a full
   window again.
4. **Given** a recovery time of 0 (the default), **Then** behaviour is unchanged to the byte:
   the first passing result closes the incident.

### Edge cases and interactions

- **Flapping**: a closing is counted as a change for flapping when it really happens, not when
  the first pass arrives; failures inside the window are not changes (nothing closed). An
  unstable incident waits for its quiet period only after the window ends.
- **Maintenance**: the window counts through maintenance like any other time; the incident
  closes silently if it was never announced, exactly as today.
- **Parent incident**: an object failing because of a parent incident (impacted) uses its own
  recovery time before it is listed as recovered. When a parent incident ends while a child is
  in its recovery window, the child is passing, so it is not re-armed as failing (`ReleaseS`
  applies only to children that are still failing).
- **Restart**: the window is not stored. After a restart, the first passing result of an object
  with an open incident starts a full window; the incident can stay open for at most one
  recovery time longer than it would have.
- **Silence**: like confirmation, the engine clock closes the window; a check that stops
  reporting after a pass still closes once the time has gone by.

## Requirements *(mandatory)*

- **FR-001**: A check has `recover_s`, whole seconds, 0 to 3600, default 0 (off).
- **FR-002**: With `recover_s` > 0 a confirmed failure ends only after the object has passed
  for `recover_s` seconds with no failing result in between.
- **FR-003**: The resolved event of such an incident carries `recovery_s`, and the incident
  timeline says plainly that it closed after N seconds of passing.
- **FR-004**: The resolved notification is sent once, when the incident closes.
- **FR-005**: `recover_s` is in the check API, the check form beside the confirmation time (en
  and pt-BR), and the configuration file (omitted when 0), and survives backups.
- **FR-006**: With `recover_s` 0 nothing changes in the engine, the API output, or the export
  (the key is omitted).

## Assumptions

- **Scope is checks** (a host takes its host check's value). Targets (collection of a node) and
  thresholds are left out: a target's `confirm_s` is a collection failure with a distinct path,
  and a threshold already has its own hold time (`for_s`) and hysteresis margin. Adding either
  later is the same field.
- **Name**: `recover_s`, label "Up for" / "Estável por" (mirror of "Down for" / "Fora do ar por").
- **Range** 0 to 3600, as `confirm_s`.
- **Display while recovering**: the object keeps showing as down, because the incident is open.
- **No timeline event at window start or reset**: they would add noise on a flapping service;
  only the closing says it.
