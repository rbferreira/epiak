# Feature Specification: Notification routing and on-call schedules

**Feature Branch**: `notify-routing`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #70, "Notification routing rules and on-call schedules". ADR-0005 lists both as
non-goals of v1 and says "Which recipient gets which severity is a spec"; this is that spec.

**Decisions this spec builds on**: ADR-0005 (severities, the notification model; unchanged), spec 002
(notifications, reminders), spec 037 (channels), spec 042 (escalation: a raised severity is simply the
incident's severity here). No new ADR: the model of an incident's notifications does not change, only
which channels receive them.

## User Scenarios & Testing

### User Story 1 - Each incident reaches the right channels (P1)

**Acceptance Scenarios**:

1. **Given** no rule exists (the default), **When** an incident notifies, **Then** every enabled
   channel receives it, exactly as before.
2. **Given** the rules "critical with label env=prod -> telegram-oncall and ntfy" and "medium ->
   email", **When** a critical incident opens on a host labelled env=prod, **Then** only the Telegram
   and ntfy channels get it; a medium one reaches only email.
3. **Given** several rules match, **Then** the first one, in the order of the list, decides.
4. **Given** rules exist and none matches, **Then** every enabled channel receives it and the server
   logs that it fell back. A rule that matches nothing deliverable (its channels disabled, nobody on
   call) falls back the same way. A notification never goes nowhere without a line in the log.
5. **Given** an incident has been notified, **When** the rules, the schedule or the channels change,
   **Then** that incident's later messages (reminders, acknowledgement, recovery, the edit that adds
   the probable cause) go to the channels that got its opening.
6. **Given** a rule with no severity and no label, **Then** it matches everything: that is how a
   default route is written, last in the list.

### User Story 2 - On-call schedules (P1)

1. A schedule has a name, a time zone, a weekly hand-over (weekday and time), an ordered list of
   people and the day the rotation starts on. A person is an Epiak user (optional) and the channels
   that reach them (one or more).
2. A rule can target a schedule: it then reaches the channels of whoever is on call at the moment
   the incident first notifies.
3. The screen shows, for every schedule, who is on call now and until when, and who is next.
4. The rotation moves one person per week at the hand-over, in the schedule's own zone, across
   daylight-saving changes.

### User Story 3 - Configurable, audited, portable (P1)

1. Settings > Routing edits the rules (ordered) and the schedules; one Save writes both.
2. The change is audited as `routing.update` (counts of rules and schedules, and the schedules
   added, changed or removed).
3. Rules and schedules are exported and imported by configio and are part of backups (they are in
   the database).

## Requirements

- **FR-001** `GET /routing` returns `{rules, schedules, on_call}`; `PUT /routing` replaces rules and
  schedules together, atomically, after validating them (admin only).
- **FR-002** A rule is `{severities, labels, channels, on_call}`; severities from `critical, high,
  medium, info` (empty: any), labels `key` or `key=value` pairs that must all match the root's labels
  (empty value: the label exists), channels by name, on_call by schedule name. A rule needs at least
  one channel or schedule.
- **FR-003** A schedule is `{name, timezone, weekday (0 Sunday to 6), handover ("HH:MM"), starts_on
  (date), members: [{user, channels}]}`; a member has one or more channels; `user`, when given, must
  be an existing Epiak user. At least one member; a schedule that a rule uses cannot be left out of
  the same `PUT`.
- **FR-004** The first time an incident is queued for notification, the engine's enqueue evaluates the
  rules and stores the recipients in `incident_routes`; later events of that incident read them.
  An incident with no stored route and no rule gets the "everyone" route: today's behaviour,
  including a channel created afterwards.
- **FR-005** Lifecycle messages (started, restarted, stopping) always go to every enabled channel.
- **FR-006** Labels come from the root's host or from the target (a target root). Everything that
  belongs to a host carries the host's labels: its host, agent and check roots (micro-outages and
  certificate notices included), its containers and Docker engine, and the limits of a package on it.
  A root with no labels matches only rules without labels.
- **FR-007** With no rules and no schedules, behaviour and stored rows are identical to today
  except for the one `incident_routes` row per notified incident.

## Out of scope

- A second rule continuing after a match ("continue" flag) and rules by object name or time of day.
- Escalating to the next person when nobody acknowledges (spec 042 left it for this area; a later
  spec).
- Overrides for one week ("swap shifts") and rotations other than weekly.
- Per-user personal channels linked to accounts (#73): a member lists channels by hand until then.
- Labels of a threshold or alert-rule series that no package names (nothing says which host it is on).

## Assumptions

- First matching rule wins, as the issue's example reads ("evaluated in order").
- A rule without severity and label is the default, last in the list; there is no separate default
  setting.
- The whole routing is one document replaced at once, not one request per rule: order matters and
  rules refer to schedules by name. It has no version/ETag; the last Save wins, and it is audited.
- Rules and schedules refer to channels by id inside the database, so renaming a channel changes
  nothing and a deleted channel simply drops out (the fallback covers a rule left empty).
- An existing open incident at upgrade has no stored route and counts as "everyone".
- Reminders follow the opening's recipients, so a hand-over in the middle of an incident does not
  change who is bothered. (Reasoning: the person who was told is the one who is on it.)
- The default `starts_on` is the date of the latest hand-over at the time the schedule is saved,
  so the first member is on call right away.
- A schedule member's `user` must exist when the routing is saved, also when it is imported: a
  configuration file does not carry users, so on a fresh server create the users before importing.
- A rule matches labels of the incident's host (host, agent and check roots) or target (target
  roots) at the moment the incident first notifies.
