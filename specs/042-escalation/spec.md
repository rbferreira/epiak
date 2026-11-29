# Feature Specification: Escalation

**Feature Branch**: `escalation`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #67, "Escalation: severity rising with repeats". ADR-0005 lists escalation as a
non-goal of v1 ("severity rising with the number of repeats"); this spec builds the first form of it.

**Decisions this spec builds on**: ADR-0005 (severities, notification model; unchanged), spec 002
(the incident engine, flapping), spec 027 (the incident timeline), spec 037 (channels: a raised
severity is just the incident's severity to them). No new ADR: severities and their meaning do not
change, only which one a repeating incident opens with.

## User Scenarios & Testing

### User Story 1 - A repeating failure is taken more seriously (P1)

**Acceptance Scenarios**:

1. **Given** escalation is off (the default), **When** an object fails again and again, **Then**
   every incident opens with the object's own severity, as before.
2. **Given** escalation on with "3 incidents in 24 h", **When** an object opens its third incident
   inside 24 h, **Then** that incident opens one level higher (medium -> high, high -> critical,
   info stays info); the first and second open at the object's own severity.
3. **Given** an incident already critical, **Then** it stays critical; nothing goes above it.
4. **Given** the incident opens raised, **Then** its notification carries the raised severity, and
   its timeline says "Severity raised from high to critical: 3rd incident in 24 h".
5. **Given** an incident that is open and is not raised, **When** another one of the same object
   opens later, **Then** only the new one is judged; a severity is never changed on an incident
   that already exists.

What counts as an incident of the same object: an incident with the same root opened inside the
window that was a real one, that is not merged into another (`merged`), not closed because the
object was removed, disabled or in maintenance, and not opened in maintenance.

### User Story 2 - Configurable, audited, portable (P1)

1. Settings > Server > Alerting has "Raise severity after N incidents of one object" (0 = off,
   2 to 50) and "Counted over" (1 h to 30 days, default 24 h).
2. Changing either is audited as `settings.update` with the field names, like every setting.
3. Both are exported and imported by configio and are part of backups (they are settings columns).

## Requirements

- **FR-001** Settings `escalation_count` (0 or 2..50, default 0) and `escalation_window_s`
  (3600..2592000, default 86400); in the API, `GET/PATCH /settings`, no new route.
- **FR-002** The engine, when opening an incident, counts the object's earlier incidents in the
  window and, if the new one reaches `escalation_count`, opens it one level higher and records an
  `escalated` timeline entry with `{from, to, count, window_s}`.
- **FR-003** The incident page shows the entry as a line of the timeline (a severity mark); the
  text is translated in `en` and `pt-BR`.
- **FR-004** With escalation off, behaviour and stored rows are identical to today.

## Out of scope

- **Escalating an incident left unacknowledged.** Raising an incident that is already open changes
  a severity that reminders, merges, the panel and channel messages key on while it lives, and
  needs "who is to be told next", which is routing and on-call (#70). Not done here; with the
  existing reminders (spec 002) it is a separate, later spec.
- Raising more than one level, or a ladder with different counts per level.
- Per-object overrides: the rule is global, like flapping's.

## Assumptions

- One level up, not a ladder; "3 in 24 h" is the maintainer's own example in the issue's spirit.
- Info is never raised: ADR-0005 keeps info on the panel only, and an administrator who chose info for an object chose not to be notified (changed in review, 2026-11-15).
  It is opt-in, so nobody gets it by surprise.
- Micro-outage (`/blips`) incidents are judged like any other: they have their own root.
- Unstable (flapping) incidents are counted and raised like the others.
- The count includes the incident being opened ("3rd incident").
- The window looks back from the opening moment, counting incidents by their `opened_at`.
