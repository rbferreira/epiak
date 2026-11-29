# Research: Configuration Screens

The spec adds screens only. Each item below is a choice the plan needed, with what the code already
offers measured first (2026-10-26, `main` at `dddd7bc`).

## R1. What is missing today

**Measured:** the API registers 60 write operations (`API.Routes()`). The UI calls about 15: adding
a host, a cluster or a first channel, acknowledging, maintenance from an incident, running an
action, installing an agent, knowledge entries, pinned charts, panels, the user's own settings and
the first-start restore. Missing: editing and removing hosts and checks, checks at all, collection
targets, channels after the first (edit, remove, test, preview), package thresholds and per-host
values, the maintenance screen, users, API tokens, server settings, the backup password, TLS,
backups, configuration export and import, agent updates, cluster edit and removal, the audit log.

**Decision:** the delivery order follows the spec's stories; nothing already built is rebuilt
(`NewHost`, `NewCluster`, `NewChannel`, `BackupPassword`, `Restore` become the "add" step of their
areas and are extended for editing).

## R2. FR-001: the test that no write lacks a screen

**Decision:** a Go test in `internal/api` takes the registered routes from `API.Routes()`, keeps the
writes, and reads `web/app/src/api/screens.json`, a map from each write (`"PATCH /hosts/{name}"`) to
the source file of the screen that sends it. The test fails when a write has no entry, when an
entry names a route that no longer exists, or when the named file does not contain the route's
path (its static part, `"/hosts/"`). Adding an API write without a screen fails the build.

**Rationale:** `Routes()` is the authority (it includes what the contracts files might forget); one
small JSON file is readable by both sides; checking the file's text catches a stale map.

**Alternatives:** parsing the OpenAPI contracts (spread over seven specs, not authoritative); a
Vitest reading Go sources with a regex (fragile, misses conditional routes).

## R3. Forms

**Decision:** no form library. A small `useForm` hook in `web/app/src/forms/` keeps the draft, its
dirty state and the field errors; an `ApiError` with `params.field` puts its message next to that
field, any other next to the save button. Field components extend the existing `Field`
(`TextField`, `NumberField` with unit, `Select`, `Toggle`, `LabelsField` key=value rows,
`SecretField`, `DurationField`). The message is the API's own: it answers in the session's
language, so the form says exactly what the API says (FR-002).

**Rationale:** about fifteen forms of three to fifteen fields; a library would cost more bundle and
idiom than it saves.

## R4. Unsaved changes and leaving a screen

**Measured:** the app uses `<BrowserRouter>`; `useBlocker` needs a data router.

**Decision:** move to `createBrowserRouter(createRoutesFromElements(...))` with the same route tree
(a mechanical change in `App.tsx`), then `useUnsaved(dirty)` = `useBlocker` with the design
system's confirmation dialog, plus `beforeunload` for closing the tab.

**Alternatives:** intercepting link clicks by hand (misses `navigate()` calls and the back button).

## R5. Conflicts (FR-003)

**Measured:** every write already takes `If-Match` and answers 409 `version_conflict`; the screen reads the object again.

**Decision:** on that conflict the form keeps the draft and shows a `Conflict` panel listing the fields that
changed since it was opened (loaded vs current), with "Reload theirs" and "Save mine over theirs"
(which sends the current version). No merge.

## R6. Secrets (FR-005)

**Decision:** `SecretField` shows "set" or "not set" from the object's `has_secret`, with "Replace"
(opens an input, sent only when typed) and "Remove" (sends empty). Generated values (API token, a
webhook's secret) are shown once in the existing `CopyText` with the sentence that they will not be
shown again.

## R7. Bulk changes (FR-008)

**Measured:** hosts have labels; checks have none (labels are a host's, spec 002). A maintenance
window names one object.

**Decision:** the hosts list gets a selection column and a bar with "Add label", "Remove label" and
"Maintenance…"; the checks list gets the selection and "Maintenance…" only. Each object is one API
call (`PATCH /hosts/{name}` with its version; `POST /maintenance` per object), four at a time; the
bar shows progress, then a list of what failed and why. No bulk endpoint: at 500 hosts this is
seconds, and each change is audited as any other.

**Spec note:** FR-008's "label" applies to hosts, the only objects with labels.

## R8. Template preview (FR-006)

**Decision:** the channel page's template editor sends `POST /channels/{id}/preview` with the
draft, 300 ms after typing stops, and shows the rendered message in the channel's language, or the
API's `template_*` error with its position. A channel being created shows the default templates;
editing them comes after it is saved (it needs an id).

## R9. Maintenance: next runs before saving

**Measured:** the server computes `NextStart` for saved windows (time zone, cron); the UI cannot
repeat that logic without drifting.

**Decision:** one read-only route, `POST /maintenance/preview`: takes the same body as a create and
returns the next five runs and every run of the next 31 days (start and end, at most 64) in the
server's time zone, or the field error. It
stores nothing. The calendar shows the next 30 days of all windows from `GET /maintenance` plus
the previews.

## R10. TLS: check before switching

**Measured:** `PUT /tls` validates and installs in one step.

**Decision:** one read-only route, `POST /tls/check`: the same body, the same validation, returns
the certificate's names, issuer and expiry without installing. The screen shows them, says that
current sessions end, and only then sends `PUT /tls`.

## R11. Settings with consequences

**Decision:** shortening a retention compares the new value with the oldest data in `GET /status`
(`storage.raw_oldest`, each level's `oldest`) and says what will be deleted, with dates, before the
save. Everything else in settings shows its range and unit from `GET /settings` and the API's
errors.

## R12. Agent updates live

**Decision:** while an update is in progress, the agents screen reads `GET /agent-updates` every
3 s (and on each `config` event); waves, progress and outcome come from it. No new event type.

## R13. Where the screens live

**Decision:** one **Settings** area (`/settings`) replaces the rail's link to "My settings": a
short index of sections in the order of the spec's stories, each section its own lazy route. An
object's own configuration stays on its page (host, check), with an Edit button that opens the
form on the same route (`?edit=1`), so a link to a host never changes.

## R14. Phone

**Decision:** as DESIGN.md §4 Pages and §8: sections stack to one column under 760 px, controls are
44 px, lists scroll inside their panel, the bulk bar becomes a bottom sheet. Designed for a desktop
and working on a phone (ADR-0009); no phone-specific flow.
