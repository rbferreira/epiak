# Feature Specification: Configuration Screens

**Feature Branch**: `006-configuration-screens`

**Created**: 2026-10-16

**Status**: Clarified

**Input**: User description: "Every configuration that exists editable in the UI (Principle III):
the screens spec 004 left out, so that nothing in Epiak needs the API or a file."

**Decisions this spec builds on**: the constitution's Principle III ("every configuration that
exists MUST be editable in the UI"), ADR-0009 (configuration screens designed for a desktop and
working on a phone), ADR-0005 (templates edited with a live preview), ADR-0007 (backup, restore,
export and import from the UI), ADR-0008 (agents older than the server listed with an update
button and "update all"). Spec 004 provides the UI, its session, live updates and the daily
screens; specs 001 to 003 provide every operation through the API. This spec adds screens only:
no new configuration.

## Clarifications

### Session 2026-10-26

- Q: Bulk changes in this spec, or later? → A: In this spec, only labels and maintenance: select
  many hosts or checks, then add or remove a label, or put them in maintenance. Disabling and
  removing many at once stay out, because one mistake there takes a lot with it (backlog).
- Q: Forms only, or also a YAML editor of the whole configuration? → A: Both are wanted. This spec
  builds the forms; the YAML editor comes after it, as its own piece of work, with the same preview
  as an import (backlog).
- Q: Design system first, or spec 004's components? → A: Moot: the design system (spec 007,
  ADR-0014) is merged. These screens are built on it and follow `docs/design/DESIGN.md`.
- Since this draft, the monitoring packages spec (005) and the knowledge base spec (009) added
  configuration: Proxmox VE clusters, package thresholds and their per-host values. FR-001 covers
  them like everything else; screens that already exist (adding a cluster, choosing a package,
  knowledge entries) are kept and completed, not rebuilt.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Change what is checked (Priority: P1)

An administrator opens a host, edits its address and labels, adds an HTTP check with a header and
an expected text, makes the router a dependency, and removes an old check. Each form explains its
fields with examples, refuses what the API refuses with the same message, and keeps what was typed
when something is wrong.

**Acceptance Scenarios**:

1. **Given** any host, check or collection target, **When** an administrator opens it, **Then** every
   field the API accepts can be changed there, and removing it asks for confirmation naming what it
   takes with it (its checks, its history kept).
2. **Given** a check type (ping, TCP, DNS, HTTP(S), TLS), **When** it is chosen, **Then** only that
   type's fields are shown, with the defaults filled in.
3. **Given** a secret field (an HTTP password, an exporter token), **When** the form opens, **Then**
   it shows only whether a secret is set, and can replace or remove it.
4. **Given** two administrators editing the same object, **When** the second saves, **Then** they
   see what changed meanwhile instead of overwriting it.

---

### User Story 2 - Who is told, and how (Priority: P1)

An administrator adds a second Telegram group for the night shift, edits the opening message so the
first line names the site, sees the message change as they type, and sends a test.

**Acceptance Scenarios**:

1. **Given** the channels screen, **When** an administrator adds, edits, disables or removes a
   Telegram or webhook channel, **Then** it works as through the API, and a webhook's generated
   secret is shown once.
2. **Given** a template being edited, **When** the text changes, **Then** the preview shows the
   message as it would be sent for an example incident, in the channel's language, and an invalid
   template says where it is wrong.
3. **Given** a threshold of a package, **When** an administrator changes its value, duration,
   margin or severity, or disables it, **Then** the change applies to the next evaluation.

---

### User Story 3 - Planned work (Priority: P2)

An administrator schedules a maintenance window every Sunday from 02:00 to 04:00 for a cluster
node, and a one-off window next Tuesday for a database, and sees on a calendar when each will run.

**Acceptance Scenarios**:

1. **Given** the maintenance screen, **When** a window is created as once, weekly, monthly or cron,
   **Then** its next runs are shown before it is saved, in Epiak's time zone.
2. **Given** an active window, **When** it is ended early, **Then** its objects leave maintenance
   at once.

---

### User Story 4 - People, access and the server itself (Priority: P2)

An administrator adds an operator, creates a read-only API token for Grafana, installs the
company's TLS certificate, changes the retention, and sets Epiak's public address.

**Acceptance Scenarios**:

1. **Given** the users screen, **When** a user is added, changes role, is disabled or removed,
   **Then** it works as through the API, and the last enabled administrator cannot be removed.
2. **Given** an API token created, **When** it is shown, **Then** its value appears once, with a
   copy button, and never again.
3. **Given** the settings screen, **When** a setting is changed, **Then** its range and unit are
   shown, and a change with consequences (retention shorter than the data kept) says what it will
   delete before it is saved.
4. **Given** a new TLS certificate and key, **When** they are uploaded, **Then** Epiak checks that
   they match and shows the new certificate's names and expiry before switching.

---

### User Story 5 - Backups, moving and configuration files (Priority: P2)

An administrator takes a backup before an upgrade and downloads it, changes the automatic backup's
schedule, exports the configuration to keep it in git, and imports a changed file after reading
the preview of what it will change.

**Acceptance Scenarios**:

1. **Given** the backups screen, **When** a manual backup is requested, **Then** its password is
   required, its progress and size are shown, and it can be downloaded.
2. **Given** a restore, **When** it is requested, **Then** Epiak says that everything will be
   replaced, takes a backup first, and asks for confirmation.
3. **Given** a configuration file chosen for import, **When** it is read, **Then** the screen lists
   what will be added, changed and removed, and nothing changes until it is applied.

---

### User Story 6 - Agents and the audit log (Priority: P3)

An administrator sees which agents are older than the server, updates one, then all, watching the
waves; later they look up who put a host in maintenance last night.

**Acceptance Scenarios**:

1. **Given** agents older than the server, **When** the agents screen opens, **Then** they are
   listed with an update button each and "update all", and each update's wave, progress and outcome
   are shown live.
2. **Given** the audit log, **When** it is filtered by user, action and period, **Then** the
   entries match the API's.

---

### Edge Cases

- A form left with unsaved changes: leaving the screen asks first.
- An object removed by someone else while open: the screen says so and offers to go back.
- A restore or a TLS change ends the current sessions: the screen says so before, and the login
  comes after.
- A setting refused by the server for a dependency between settings: the message names both.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: Every write operation of the API reference MUST be possible from a screen; the list of
  operations without one MUST be empty (Principle III). A test MUST check it against the API
  reference.
- **FR-002**: Every form MUST show the API's validation messages next to their fields, and keep what
  was typed.
- **FR-003**: Changes MUST be sent with the version the screen showed; a conflict MUST show the
  current version (spec 004 FR-013).
- **FR-004**: Removals and changes with consequences MUST say what will happen and ask for
  confirmation (spec 004 FR-014).
- **FR-005**: Secrets MUST never be shown back; generated secrets MUST be shown once (Principle VI).
- **FR-006**: The template editor MUST preview the message live, for an example incident, in the
  channel's language (ADR-0005).
- **FR-007**: Screens MUST be designed for a desktop and work on a phone (ADR-0009).
- **FR-008**: The lists of hosts and checks MUST let an administrator select many and, at once,
  put them in maintenance, and for hosts (the objects that have labels) add or remove a label; the
  result MUST name each object that failed and why. Disabling and removing many at once are out of
  this spec.
- **FR-009**: The configuration MUST be editable through forms, with the file for export and import.
  An editor of the whole configuration as YAML in the UI is wanted and comes after this spec; the
  forms MUST not depend on it.
- **FR-010** (added 2026-11-22, issue #274): The maintenance form MUST close when the server
  answers the save, with the window in the list, without waiting for the list or the previews
  to load again; while the save is on its way it MUST NOT be sent again, and after a failure it
  can be. The host and check forms of a host's page MUST wait for no more than what they changed
  (the host, its list of checks), never for the page's charts.
- **FR-010**: The screens of this spec MUST be built on Epiak's design system (spec 007, ADR-0014)
  and follow `docs/design/DESIGN.md`.

### Key Entities

No new entities: every screen edits objects of specs 001 to 003 through the API.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: No configuration of Epiak needs the API or a file: the test of FR-001 lists no
  operation without a screen.
- **SC-002**: A person new to Epiak adds an HTTP check with a header and an expected text, and a
  weekly maintenance window, each in under 2 minutes, without documentation.
- **SC-003**: Every screen passes the automated accessibility check with no serious violation.

## Assumptions

- The audit log, agents and action runs are read here; nothing new is recorded.
- Configuration screens are reached from one "Settings" area for the server and from each object's
  own page for that object.
