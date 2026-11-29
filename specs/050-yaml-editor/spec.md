# Feature Specification: YAML Editor of the Whole Configuration

**Feature Branch**: `yaml-editor`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #84 (backlog): an advanced screen that shows the whole configuration as YAML,
lets the administrator edit it, shows what an import would add, change and remove, and applies it
only after confirmation.

**Decisions this spec builds on**: ADR-0007 (the database is the source of truth, the YAML file is
a snapshot, import shows a difference and applies all or nothing), spec 001 (export and import
API), spec 006 (configuration screens, the file screen of story 5), spec 030 (the frame and
patterns of Settings screens), Constitution Principle V (advanced capabilities are revealed
progressively, never in the way of the basics) and Principle VI (secrets are write-only).
No new ADR: nothing here changes a decision.

## What already exists

The export, preview and apply API is in place and is the whole backend of this feature:

- `GET /config/export`: the document, secrets as placeholders (`internal/configio`, `Export`).
- `POST /config/import/preview`: the difference (added, changed, removed, missing secrets) and a
  `diff_hash`; nothing changes (`Preview`).
- `POST /config/import/apply?diff_hash=…`: applies the same difference in one transaction, refused
  if the configuration changed since the preview (`Apply`). Audited as `config.import`.

The file screen (`/settings/config`, spec 006 story 5) already does the import with a file chosen
from disk. This feature adds a screen that works on the same document in the browser. **Nothing
new on the server**: no route, no contract change, no migration. The new screen is the
browser's counterpart of the file screen, sharing its diff view.

## User Scenarios & Testing

### User Story 1 - Edit the whole configuration as YAML (P1)

An administrator opens the advanced screen, sees the configuration as the document the export
produces, edits it, and checks what the change would do before applying it.

**Acceptance Scenarios**:

1. **Given** an administrator, **When** they open the screen, **Then** the textarea holds exactly
   the document `GET /config/export` returns, in a monospace font, and nothing has changed yet.
2. **Given** an edited document, **When** they press Preview, **Then** the screen lists what would be
   added, changed (with the fields that differ) and removed, as the import screen does, and the
   secrets a new target still needs. Nothing is written.
3. **Given** a preview with changes, **When** they press Apply, **Then** the same text that was
   previewed is applied with its `diff_hash`, and the screen reports it as imported.
4. **Given** a preview, **When** the text is edited again, **Then** Apply is not offered until the
   text is previewed again (the preview belongs to the text it was made from).
5. **Given** the configuration changed after the preview, **When** Apply is pressed, **Then** the
   server refuses (stale preview) and the screen asks to preview again. Nothing is applied.
6. **Given** the document is unchanged or edited so that nothing differs, **Then** the screen says
   there is nothing to do and offers no Apply.
7. **Given** "Remove what the file leaves out" is on, **Then** Preview and Apply both use it, as the
   import does. It is off by default.
8. **Given** the document is the export, **Then** it carries no secret values: a secret is a
   placeholder, as in the export today. An edited secret value is written only where the document
   gives a new value for a new target, as in the import today.

### User Story 2 - Errors point to the line (P2)

**Acceptance Scenarios**:

1. **Given** a syntax error or an unknown field, **When** Preview is pressed, **Then** the message
   from the server is shown and, when the server gives a line number, the screen names the line and
   moves the caret to it.
2. **Given** an object that is invalid (for example a target with a `ftp://` URL), **Then** the
   message names the problem as the server reports it; the server gives no line for these, and
   the screen does not invent one.
3. **Given** any error, **Then** nothing is changed (the server guarantees it; the screen shows
   the error and keeps the text).

### User Story 3 - Advanced, and out of the way (P1)

**Acceptance Scenarios**:

1. **Given** an administrator, **Then** the Settings index shows the editor under a group named
   "Advanced", after the System group, with a line saying what it is.
2. **Given** an operator or a viewer, **Then** the editor is not listed and its route is not
   reachable (the API refuses them anyway: `config/export` and both import calls need admin).
3. **Given** the basic settings, **Then** nothing about them changes: the file screen and the
   other screens are as before.

## Requirements

- **FR-001** The screen is at `/settings/yaml`, admin only, in a new Settings group "Advanced".
- **FR-002** The textarea shows `GET /config/export` as is, in the monospace token `--mono`, with
  spell-check off.
- **FR-003** Preview and Apply send the textarea's text to the existing preview and apply
  endpoints; there is no second parser or applier in the UI.
- **FR-004** The diff is shown by the same view as the file screen (shared component).
- **FR-005** Apply uses the `diff_hash` of the preview of the same text; an edit after the preview
  clears the preview.
- **FR-006** A line number is read from the server's error detail, when present, and used to place
  the caret. No line is inferred otherwise.
- **FR-007** Secrets: nothing new leaves the server; the document is the export.
- **FR-008** Every apply is audited as today (`config.import` with the counts). The export that
  loads the editor is audited as `config.export`; this is the existing behaviour of the export and
  is kept.
- **FR-009** All text is in `en` and `pt-BR`.

## Out of scope

- A syntax-highlighting or code-editor library (a plain monospace textarea is enough).
- Undo history beyond the browser's own; leaving the screen discards unapplied text.
- A separate server-side validator for line numbers in object errors (configio does not report
  lines for them today).

## Assumptions

- **A1** No server change is needed: the API already covers export, preview and apply, so the spec
  is a screen plus a shared component. This is the answer to the question the issue leaves open.
- **A2** "Advanced" is a new Settings index group after System, not a hidden page: Principle V says
  the depth is revealed, not hidden, and the group heading says what it is.
- **A3** The editor is admin only, like the file screen and the export.
- **A4** Preview and Apply take the text the administrator sees, not the export fetched again, so
  what is previewed is what is applied.
- **A5** Leaving the screen with unapplied text discards it. A confirmation prompt is not added;
  the textarea is not a store.
- **A6** The line is taken from the server's text (`line N`, as yaml.v3 writes it), so the UI does
  not depend on a parser of its own.
- **A7** Opening the editor writes a `config.export` audit row, because it is an export. Apply writes
  `config.import` as it does now. Preview is not audited, as today.
