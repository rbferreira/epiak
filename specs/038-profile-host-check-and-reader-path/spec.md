# Feature Specification: Profile, Host Check and Reader Path

**Feature Branch**: `small-settings`

**Created**: 2026-11-14

**Status**: Draft

**Input**: Three follow-ups left by the reviews of 2026-11-13: Epiak's own use is always compared
against the Standard profile (#100); the availability report asks the API for hosts that have no
host check and is refused (#102); the Proxmox and Coolify readers sit outside Epiak's path to the
network, so a blip opens a cluster incident on top of the grouped one (#106).

**Decisions this spec builds on**: ADR-0011 (the budgets per profile), spec 018 (Epiak from the
inside), spec 019 (the path to the network, ADR-0005's dependency rules), spec 006 (everything is
editable on a screen). No new ADR: each item extends a mechanism that already exists.

## User Scenarios & Testing

### User Story 1 - Epiak on a small machine is judged by the small budgets (P1)

**Acceptance Scenarios**:

1. **Given** the default, **When** *Settings → Epiak itself* opens, **Then** the Standard budgets
   apply, as before.
2. **Given** *Settings → Server → Epiak itself → Reference profile* set to Small and saved,
   **When** the screen (or `GET /status/inside`) is read, **Then** the profile is `small` and
   memory, series and disk are compared against 384 MiB, 10,800 series and 6 GB.
3. **Given** a value other than `standard` or `small`, **When** it is saved, **Then** it is refused
   naming what is allowed and nothing changes.
4. **Given** a configuration export, **Then** it carries `self_profile`; importing a file with it
   sets it, and a file without the key leaves it unchanged.

### User Story 2 - The availability report does not ask what it knows will be refused (P2)

**Acceptance Scenarios**:

1. **Given** a host with no host check, **When** the availability report runs, **Then** the browser
   makes no request for it and the row reads "no host check", as it did after the first refusal.
2. **Given** the overview, **Then** each host row carries `has_host_check`, true or false; other
   rows do not carry it.
3. **Given** an API client that asks `GET /availability?host=X` for such a host, **Then** it still
   gets 400 `host_without_check`.

### User Story 3 - A reader's failure is part of the path's incident (P2)

**Acceptance Scenarios**:

1. **Given** path hosts named, **When** a path host has an incident and a Proxmox cluster's or
   Coolify instance's reader cannot reach its API, **Then** the reader's failure is listed as
   impacted by the path host's incident and is not announced on its own.
2. **Given** the path healthy, **When** a reader fails alone, **Then** it opens its own incident
   after its confirmation time, as before.
3. **Given** no path hosts named (the default), **Then** nothing differs from before.

## Requirements

- **FR-001**: `settings.self_profile` (`standard` | `small`, default `standard`) is read and written
  through `GET`/`PATCH /settings`, validated, audited, exported and imported, and editable in
  *Settings → Server* in both languages. `GET /status/inside` uses it.
- **FR-002**: Overview host rows carry `has_host_check` (true when the host has a host check),
  taken from the host list the overview's cached shape already reads: no query per host. The
  availability report skips hosts where it is false. The API's 400 is unchanged.
- **FR-003**: The readers of Proxmox clusters and Coolify instances are marked as probed from the
  server (`Node.Probe`) and `WithVantage` runs after they are added, so they depend on the path
  hosts as checks do (spec 019 FR-001 to FR-005, unchanged).

## Assumptions

Made without the maintainer, who was away.

- **The profile is a plain setting, not detected.** Epiak does not guess the machine from its CPU
  or memory; the administrator says. `profile_assumed` stays in the answer for old clients and is
  now always false, since the profile is chosen (the default is also a choice). The page tells
  where to change it.
- **No third profile.** ADR-0011 has two; the setting offers those two.
- **`has_host_check` is on overview rows, hosts only** (`omitempty` on a pointer, so a check row has
  no field). The host list (`GET /hosts`) already says it with `host_check`, the check's name or null.
  The brief's "hide the run action on the host page" does not apply: the refusal comes from the
  availability report, the only caller of `GET /availability?host=`.
- **Readers do not wait for the path to report.** Their confirmation time (one minute) is longer
  than the 30 s wait of spec 019, so they take the "does not wait" branch there; what holds them is
  an open path incident and the quiet minute. The scheduler's trigger of the path hosts' checks
  (FR-004) is for checks and is not extended: a reader is not a check.
- **A small extension, not a structural decision.** The engine already treats any node with
  `Vantage` generically; only the inventory wiring changed, so ADR-0005 and spec 019 stand.
- Out of scope: detecting the machine's profile, per-reader path settings.
