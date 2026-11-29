# Feature Specification: Alert Rules Written in PromQL

**Feature Branch**: `promql-rules`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #90 (maintainer, 2026-10-14): alongside the package thresholds, a user writes any
PromQL expression as a rule, in an advanced part of the interface, out of the way of the basics.

**Decisions this spec builds on**: ADR-0005 (incident opening, margins), ADR-0010 (the PromQL
engine and its limits), spec 002 (thresholds, the evaluator, incident keys), spec 005 (package
thresholds users adjust or disable), constitution Principle V (simple outside). No new ADR.

## User Scenarios & Testing

### User Story 1 - Write a rule (P1)

An administrator opens Settings > Thresholds, scrolls to **Advanced: rules in PromQL**, and adds a
rule: a name, a PromQL expression that returns the series in breach (`node_load1 > 8`,
`up == 0`), a duration, a severity and optional labels.

**Acceptance Scenarios**:

1. **Given** an expression that does not parse, or fails to run within the query limits, **When**
   saved, **Then** it is refused with the reason and nothing is stored.
2. **Given** a valid expression, **When** saved or checked, **Then** the answer says how many
   series it returns now, and lists up to 10 of them.
3. **Given** a name already used by another rule, **Then** it is refused (`name_taken`).

### User Story 2 - The rule opens incidents (P1)

1. **Given** an enabled rule whose expression returns a series for `for` seconds, **Then** an
   incident opens on the host named by the series' `host` label (or the host of its collection
   target, as for thresholds), held while that host is down; with no host the incident is
   standalone.
2. **Given** the series stops being returned, **Then** the incident closes (recovered).
3. **Given** the query fails, **Then** open incidents stay (a failed query is not a recovery).
4. **Given** a rule disabled or deleted, **Then** its open incidents close (removed).

### User Story 3 - Keep them apart (P2)

Rules are listed in their own section, below the package thresholds, with enable/disable, edit and
delete. They are in the exported configuration and survive export/import; every change is audited.

## Requirements

- **FR-001** A rule has: name (unique, 1..100), expression, `for_s` (0..86400), severity, labels
  (`name=value` pairs, at most 10), enabled, version.
- **FR-002** The expression is validated on save: it parses, runs at the current time within the
  query limits, and the response carries `series` (count) and `sample` (up to 10 label sets).
  `POST /alert-rules/check` does the same without saving.
- **FR-003** Evaluation reuses the threshold evaluator: same loop, pending/for logic, host
  parenting, rename handling and incident engine; keys are `threshold:r<id>/<hash>`, so the
  incident persistence, resume and notification paths of thresholds apply unchanged.
- **FR-004** A rule has no value and no margin: a series present is in breach, a series absent is
  recovered (the expression carries the comparison).
- **FR-005** Reads need read permission; writes need admin; every write is audited
  (`rule.create`, `rule.update`, `rule.delete`).
- **FR-006** Configuration round trip: `rules` in the configuration file (by name), exported,
  validated and applied on import, in backups.
- **FR-007** (added 2026-11-22, issue #271) A rule's id is never given to another rule, also
  after a restore that keeps history. Where one was already given again, what is older than the
  rule's last creation in the audit log (incidents, impacts and their knowledge) moves to an id
  no rule has; a rule with no creation on record is left as it is.

## Assumptions (choices made for the maintainer)

- **Expression only**, no separate operator and value: PromQL already compares (`> 8`), and a
  second form would be a second way to say it. The expression returns the series in breach.
- **Labels** are annotations: shown in the list and appended to the incident's name after the host.
  They do not change which host an incident is on.
- **Package thresholds are untouched**: rules live in their own table (`alert_rules`) and their own
  routes, so a rule cannot clash with a package's `(package, name)` and no override applies to it.
- The rule's expression is not rewritten when a host is renamed (spec 036 lists thresholds only).
- Rules are not backtested here (spec 053 owns the backtest).
- A rule checks every 30 s like the thresholds (the evaluator interval).
