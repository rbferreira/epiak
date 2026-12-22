# Feature Specification: Disable and Remove Many at Once

**Feature Branch**: `017-bulk-disable-remove`

**Created**: 2026-11-13

**Status**: Draft

**Input**: Backlog item "Disable and remove many at once": the configuration screens select many
hosts or checks for labels and maintenance only; disabling or removing many at once needs a
confirmation that lists everything it takes.

**Decisions this spec builds on**: spec 006 (configuration screens, FR-008 bulk changes, FR-004
confirmations that list consequences), spec 002 (dependencies, incidents closing as removed),
ADR-0014 / `docs/design/DESIGN.md` (look). No new ADR: one route and one dialog, no new decision.

## The problem

The selection bar of the Hosts table and of a host's checks changes labels and maintenance, one API
call per object. Switching off or removing twenty checks, or retiring a dozen hosts, still means
twenty or a dozen visits to single screens, each with its own confirmation. A removal sent as a
loop of calls from the browser is also not safe: it can stop half-way, and the list the person
confirmed is only what the browser guessed.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Disable or enable many (Priority: P1)

An administrator selects hosts, checks or targets and chooses **Disable** or **Enable**. A dialog
lists every selected object by name and what the action would change, plus anything that cannot be
changed, with the reason. They confirm; everything listed changes, in one step.

**Acceptance Scenarios**:

1. **Given** checks selected, **When** Disable is chosen, **Then** the dialog lists each by name,
   and the open incidents that would close; after confirming, every listed check is disabled.
2. **Given** hosts selected, **When** Disable is chosen, **Then** each host lists the checks it
   would switch off (hosts have no switch of their own: a host is disabled by disabling its
   checks); Enable switches on the checks that are off.
3. **Given** something already in the requested state, **Then** it is listed as skipped
   ("nothing to change").

### User Story 2 - Remove many, knowing what goes (Priority: P1)

An administrator selects objects and chooses **Remove**. The dialog lists each object by name and,
per object, what goes with it: its checks, the hosts and checks that depend on it and lose that
dependency, the open incidents that close, its agent's enrolment, its maintenance windows, and the
knowledge entries that name it (kept). The button is the danger button and states the count.

**Acceptance Scenarios**:

1. **Given** a host with an agent, two checks and a dependent host, **When** removal is previewed,
   **Then** all of that is listed for it; a dependent that is itself being removed is not listed as
   losing a dependency.
2. **Given** a selection with a built-in target, a host read from Proxmox VE and a local check,
   **Then** each is listed as skipped with its reason and the rest proceeds only on confirmation.
3. **Given** confirmation, **Then** exactly what the preview listed is removed, one audit entry per
   object, or nothing changes at all if any step fails.

### User Story 3 - The list is the server's (Priority: P1)

The preview and the change are the same code on the server: a request with `dry_run` returns the
plan without changing anything; without it, the same plan is applied in one transaction.

## Requirements *(mandatory)*

- **FR-001**: `POST /api/v1/bulk` with `{action: disable|enable|remove, objects: [keys], dry_run}`.
  Keys are `host:<name>`, `check:<id>`, `target:<name>`. Administrator permission, as the single
  actions. At most 200 objects, at least 1; duplicates collapse; otherwise 400 with a translated
  message.
- **FR-002**: Every object gets an item: `apply` with what it takes, or `skip` with a reason code
  (`not_found`, `bad_key`, `builtin_target`, `proxmox_owned`, `coolify_owned`, `plugin_owned`, `local_check`, `with_host`,
  `unchanged`).
- **FR-003**: Apply runs in one database transaction: if any step fails nothing changes. One audit
  entry per selected object, as the single action writes, marked `bulk`; the dependency changes of
  a removal are recorded as the single removal records them.
- **FR-004**: The preview is computed by the apply code path (the plan is built the same way and
  only the writing is left out), never in the browser.
- **FR-005**: The selection bar offers Disable, Enable and Remove to administrators; the
  confirmation dialog follows `Confirm` (what, what goes, then the choice), lists every object,
  and shows skipped ones apart with their reason. If nothing can proceed, there is no confirm
  button.
- **FR-006**: English and Brazilian Portuguese for every text; guide in both; backlog marked.
- **FR-007** (added 2026-11-22, issue #268): the selection checkbox has a column of its own in a
  host's checks. State, name, type and measures stay on one line, aligned between rows, and on two
  lines on a phone, with the checkbox or without it (a viewer). A maintenance note goes below them.

## Assumptions

- A host has no enabled flag. "Disable a host" means disabling its checks, and "Enable" switching
  them on (including ones disabled on purpose earlier; the dialog lists them by name).
- Disabling a check or target drops its object from the incident engine, so its open incident
  closes as removed; the host check of a host stays an object of the host, so no incident is listed
  for it.
- Hosts read from a Proxmox VE cluster are skipped on removal: the next read would create them
  again. Disable and enable are allowed. The single removal does not refuse them today and is left
  as it is.
- A local check cannot be removed here, as at its single screen (`local_check_on_host`); disabling
  is allowed.
- A check selected together with its own host is skipped as `with_host`: the host's action covers
  it.
- The single removal asks with a dialog and a danger button, not a typed name, so bulk does the
  same; the button carries the count ("Remove 12 objects") and the dialog lists every name.
- The request carries no versions: the plan is built and applied in one transaction, so there is
  no gap in which another change could slip in.
- The key `target:epiak` (built-in) is accepted in a request only to be skipped.
