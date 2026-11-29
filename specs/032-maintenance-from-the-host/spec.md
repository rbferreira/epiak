# Feature Specification: Maintenance From the Host

**Feature Branch**: `maint-ondemand`

**Created**: 2026-11-14

**Status**: Draft

**Input**: Four reports from the maintainer after v0.0.12: the timeline's tick does not meet its
card (#192); an On-demand guest that is switched off raised a high alert instead of going quiet
(#193); there is no way to take a machine out of maintenance (#194); putting a machine in
maintenance is only reachable by selecting it in a list and opening Actions, and on the host's
page, on the phone, it is not there (#195).

**Decisions this spec builds on**: spec 002 (maintenance windows, incidents opened in maintenance
are not notified), spec 006 (the Maintenance screen), spec 020 (On demand: a guest expected to be
off), spec 027 (the incident timeline), spec 030 (frame and patterns of the settings screens).
No new ADR: nothing here changes a decision.

## The problems

- **#192** The short line from the marker on the timeline's central line to the card ends about
  5 px below the marker's centre. It must leave the centre and touch the card, on both sides and
  with the line on the left on a phone.
- **#193** ops-dashboard (a Proxmox container, stopped, On demand) was switched to On demand at
  11:46. The reader then mutes the host, so the host's own ping incident went away; the agent's
  silence (`agent:ops-dashboard`, high) had been covered by it and now opened an incident of its own
  at 11:47, flagged `maintenance`, with no notification (correct: an incident opened in maintenance
  is not notified). But the screens showed it as an active high alert: the overview's counter and
  "Active alerts", the top bar's alert button, the rail's count, the Incidents list.
- **#194** Production has windows of kind `switch` and `once` on hosts and checks. The Maintenance
  screen can end them, but nothing says so where the maintenance is seen: the host's page does not
  show that the host is in maintenance, nor how to end it. A host in maintenance only because it is
  an On-demand guest that is stopped has no window to end and nothing says why.
- **#195** "Put in maintenance" exists only as an action of the list's selection bar.

## User Scenarios & Testing

### User Story 1 - No incident exists in maintenance (P1)

The maintainer, after the first version of this spec showed such incidents apart and muted: "if it is
in maintenance or on demand and off, it should not be anywhere, it should not even exist."

**Acceptance Scenarios**:

1. **Given** an object, or something it depends on, in maintenance (a window, or the reader's
   mute of an On-demand guest that is stopped), **When** it fails and the failure is confirmed,
   **Then** no incident is opened, for it or for its dependents (`agent:X` under `host:X`), and
   nothing is notified. Its state series still records the time as maintenance.
2. **Given** such a failure still there when the maintenance ends (window over, ended by hand, the
   guest starts), **Then** within one engine tick (5 s) an ordinary incident opens, at that
   moment, with the dependents under their parent, and is notified as usual.
3. **Given** the object recovered inside the maintenance, **Then** nothing opens.
4. **Given** an incident open before the maintenance began, **Then** it stays as it is.
5. **Given** an incident an older version opened in maintenance and left open, **Then** the
   engine closes it (resolution `maintenance`) at its first tick while still in maintenance, and
   the failure, if it outlasts the maintenance, opens an ordinary one then. Closed rows stay as
   history.

### User Story 2 - Put in maintenance from the host's page (P1)

On a host's page the header's first action is "Put in maintenance", for anyone who may operate.
It opens a dialog: for 1 h, 4 h, until tomorrow 08:00, no end, or until a date and time chosen; an
optional note; then "Put in maintenance". Works at phone width. The same on a check's page.

### User Story 3 - End maintenance where it is seen (P1)

1. **Given** a host (or check) with a running `switch` or `once` window, **Then** its header says
   "In maintenance until <time>" (or "with no end") and offers "End maintenance"; pressing it ends
   the window now. The window stays, ended, so the time it covered stays on record.
2. **Given** a recurring window running now, **Then** the header says so and links to the
   Maintenance screen, where it is edited or removed.
3. **Given** a host in maintenance because it is an On-demand guest that is stopped (the reader's
   mute, not a window), **Then** the header says why instead of offering to end it: it follows the
   guest's state; turn off On demand to watch it while stopped.
4. **Given** a host in maintenance through a dependency's window, **Then** the header says so.
5. **Given** the selection bar of the Hosts list, **Then** "End maintenance" is the counterpart of
   "Put in maintenance": it ends the running `switch` and `once` windows of what is selected and
   names, in the result, what it could not end (a recurring window, nothing running).

### User Story 4 - The timeline's tick meets its card (P2)

The tick starts at the marker's centre and ends at the card's edge, at any height of the card, on
both sides and on the phone.

## Requirements

- **FR-001** `PATCH /maintenance/{id}` with `{"active": false}` ends a `once` window now, as it
  already ends a `switch`: its end becomes now, its start stays. A window not started has no
  end to bring forward: 400 `window_order`.
- **FR-002** `internal/incident`: a failure confirmed while `inMaintenance` is kept (`deferred`) and
  not turned into an incident; the tick opens it when the maintenance is over and it is still
  failing, parents before dependents. No API change.
- **FR-004** Quick durations: 1 h, 4 h, until tomorrow 08:00 in the user's time zone (UTC or the
  browser's, as every screen), no end (`switch`), custom (`once`).
- **FR-005** All texts in both catalogs; guide pages in both languages.

## Assumptions

- Ending a window means setting its end to now, not deleting it: the maintenance screen keeps the
  record, and the availability report reads the state samples already stored, which are not
  rewritten either way.
- A window that has not started yet is not offered "End maintenance" on the host: the host is not
  in maintenance. The Maintenance screen still removes it.
- "Until tomorrow 08:00" is always the next calendar day, even when asked before 08:00.
- Viewers see the state, not the buttons: both actions need the operate permission, as the API.
- Existing rows with `maintenance` true stay as history; those still open are closed by the engine
  (simplest correct option: the failure reopens as an ordinary incident if it outlasts the maintenance).
- The incident opened at the end of a maintenance is dated then, not at the start of the failure;
  it is reported at the engine's 5 s tick, with no new result needed.
