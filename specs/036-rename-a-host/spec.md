# Feature Specification: Rename a Host

**Feature Branch**: `rename-host`

**Created**: 2026-11-14

**Status**: Implemented

**Input**: GitHub issue #81. Today a host's name never changes: renaming means a new host, the
agent enrolled again, the old host removed, and its history left under the old name. The
maintainer asked for this after renaming a machine by hand.

**Decisions this spec builds on**: spec 002 (hosts, checks, incidents, maintenance), spec 003 (the
agent's certificate), spec 005 and 012 (hosts a reader owns), spec 006 (every write has a screen),
ADR-0010 (the storage is append-only, queries are PromQL). No new ADR: the alias table below is a
table of the existing database, read by a wrapper of the storage the query layer already has.

## The problem

A host's name is its identity in many places: it is the `host` label of every sample, the name in
other objects' dependencies, in maintenance windows, in incidents and in knowledge subjects, the
common name of its agent's certificate, and the host of pinned and panel charts. The rows that
point at the host by id (checks, threshold overrides, the agent's registry) already follow a
rename; the ones that hold the name do not.

## User Scenarios & Testing

### User Story 1 - Rename a host and lose nothing (P1)

**Acceptance Scenarios**:

1. **Given** a host with an agent, checks, dependents, a maintenance window, threshold overrides,
   knowledge entries, an open incident and pinned charts, **When** an administrator renames it,
   **Then** every one of those is reachable under the new name, none under the old one, and the
   host's version is bumped.
2. **Given** the host's agent, **When** the host is renamed, **Then** the agent keeps reporting
   with its current certificate and no enrolment: its samples are written under the new name from
   the next write on.
3. **Given** the host's charts, **When** they are drawn after the rename, **Then** one continuous
   line shows the samples written before (under the old name) and after (under the new name).
4. **Given** a host owned by the Proxmox VE or the Coolify reader, **Then** it cannot be renamed
   (409): its name follows the source.
5. **Given** a name already used by another host, or one that was another host's name, **Then** the
   rename is refused (409) and nothing changed.
6. **Given** a chart or query written by hand with the old name (`host="old"`), **Then** it keeps
   working: it reads the history under both names. The rename lists the pinned charts and panel
   charts, and the thresholds, whose expressions still contain the old name, because those are text
   and cannot be moved safely.

### User Story 2 - Rename from the host's page (P1)

On the host's page an administrator sees "Rename". It opens a dialog with the new name and, from
the server, what will move (counts) and what is kept as is; a reader-owned host says why it cannot be
renamed. After the rename the page opens under the new address.

## Requirements

- **FR-001** `PATCH /hosts/{name}` with `{"name": "<new>"}` and `If-Match` renames the host. The
  body carries only `name` for a rename (another field with it: 400 `invalid_input`, as before).
  Admin only. The answer is the host, with `renamed` listing what moved and what could not.
- **FR-002** `GET /hosts/{name}/rename-preview` (admin) says what a rename would carry: counts per
  kind and the pinned charts, panel charts and thresholds whose expression names the host; and
  `owner` (`proxmox` or `coolify`) when the host cannot be renamed.
- **FR-003** The new name follows the host-name rule (`^[a-z0-9][a-z0-9._-]{0,62}$`) and is unique
  among the hosts and the old names of other hosts. Reader-owned hosts: 409 `host_owned`.
- **FR-004** One transaction moves: the host's name; the `depends_on` of every host and check that
  lists it; maintenance windows of the host (windows of its checks follow by id); the `host` of
  pinned charts and panel charts; the host of action runs, agent gaps and agent updates; the incident
  roots, names and impacts of its objects (`host:`, `agent:`, with their `/blips` and `/notice`);
  knowledge subjects (`host:`, `agent:`) and drafts' roots; the `vantage_hosts` setting; and the
  alias row. Afterwards the incident engine, the agent service and the check scheduler are told.
- **FR-005** Alias: `host_aliases (alias, host_id, renamed_at)`. The query layer expands a `host`
  equality (old or new name) to all names of the host and reports every series under the host's
  current name; samples already stored are never rewritten.
- **FR-006** The agent's certificate keeps its old common name. The agent CA accepts a certificate
  whose serial is the host's current one and whose common name is the host's name or one of its
  old names; a renewal issues the new name.
- **FR-007** Audit: `host.renamed`, object `host:<new>`, detail `{from, to}`.
- **FR-008** Configuration export and backups name the host by its new name; aliases are history,
  not configuration, and are not exported.
- **FR-009** All texts in both catalogs; the guide in both languages (Renaming a host).

## Assumptions

- **Alias over rewriting.** The TSDB is append-only. A rename adds the old name to an alias table
  that the query layer reads; new samples take the new name. Chosen over rewriting series
  (unrealistic) and over a certificate-less identity (the agent keeps its certificate; the CA learns
  aliases). The alias is applied only when a selector has a `host` matcher; a query with no host
  matcher (a fleet-wide `sum by (host)`) shows the old name as a host of its own until its samples
  age out. Documented in the guide.
- **Old names stay reserved.** Creating a host, or renaming one, to a name that was another host's
  is refused (`name_taken`), so history is never merged into a stranger. Renaming a host back to one
  of its own old names is allowed. Aliases go with the host when it is removed.
- **Threshold incidents follow by a stable key.** A series' object key hashes its labels, host
  included. The evaluator hashes the host's first name, so open threshold incidents continue under
  the new name; their title keeps the old name until they close.
- **Recorded history is not rewritten.** Audit entries, incident events and delivered notifications
  keep the name that was true then.
- **Old exports.** A configuration file exported before a rename names the old host; importing it
  now is refused (`name_taken`) instead of creating a second host.
- **One thing at a time.** A rename request carries no other change; a failure leaves the host
  untouched (one transaction), and the rest (engine, agent, scheduler) are in-memory and re-read from
  the database by the next configuration apply.
- The dialog does not ask for a confirmation phrase: the rename is reversible by renaming back.
