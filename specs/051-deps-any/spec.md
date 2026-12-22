# Feature Specification: Dependencies Between Any Objects

**Feature Branch**: `deps-any`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #72, the maintainer's wish of 2026-10-14 (spec 002): "any object can depend on
any other, for example an application check on a database check. In v1, hosts and standalone
checks depend on hosts only."

**Decisions this spec builds on**: spec 002 (dependencies, impact, root cause), spec 005 (what a
reader owns in `depends_on`), spec 019 (vantage hosts), spec 006 (everything editable in the UI),
ADR-0005 (incident model). No new ADR: the engine already works on a graph of object keys; this
spec only lets more kinds of keys be written into it.

## User Scenarios & Testing

### User Story 1 - An application check depends on a database check (P1)

The maintainer has `app/http` on one host and `db/tcp-5432` on another. When the database check
fails, the application check should be listed under the database's incident (impacted), not open
an incident of its own and not be named a root cause.

**Acceptance Scenarios**:

1. **Given** check A depends on check B, **When** B fails and then A fails, **Then** one incident
   exists, rooted on B, with A impacted.
2. **Given** the same, **When** A fails alone, **Then** A is its own root.
3. **Given** host H depends on check C, **When** C fails, **Then** H's failure joins C's incident.
4. **Given** a check of a host (not its host check), **Then** it may depend on other objects; it
   still depends on its own host as before.
5. **Given** a dependency that would make a cycle, in any mix of hosts, checks and targets,
   **Then** the write is refused with `dependency_cycle` and the path in readable names
   (`app/http → db/tcp-5432 → app`), and nothing changes.
6. **Given** a host that depends on a check, **When** the check or its host is removed, **Then** the
   dependency is removed with it and the dependent's version moves (as today for a removed host).

### User Story 2 - Choose any object, with search, where dependencies are edited (P1)

The host form and the check form list what the object depends on as chips, and add one by typing:
the list offers hosts, checks (`host/name`) and targets, filtered as the person types, from the
server (a site may have thousands of checks).

### User Story 3 - What exists keeps working (P1)

Stored dependencies are host names; they stay valid byte for byte. Proxmox and Coolify readers
keep writing their parent host and keep what a person added next to it. Scenarios of specs 002
and 005 pass unchanged.

## Requirements

- **FR-001** An entry of `depends_on` is a *reference*: a bare name is a host (as today),
  `check:<id>` a check, `target:<name>` a target. A reference to a host's host check is stored as
  that host's name (the host check is the host's own object).
- **FR-002** Hosts, host-owned checks and standalone checks may list any reference. A check that
  belongs to a host keeps its host as a parent in addition.
- **FR-003** The graph over hosts, checks and targets (a check's owner and a target's host are
  edges too) has no cycle; the write that would close one fails with `dependency_cycle`.
- **FR-004** An unknown reference fails with `unknown_dependency` (`unknown_host` for a bare name,
  as today).
- **FR-005** Removing a host, check or target removes the references to it, as removing a host
  removes the bare name today.
- **FR-006** The incident engine, the cause finder and knowledge retrieval need no new rule: nodes'
  `Parents` already carry any key. A node whose parent is down is impacted, never a root.
- **FR-007** Export and import (`internal/configio`) round-trip them in the file form
  `check:<host>/<name>` (or `check:<name>` for a standalone one), `target:<name>`, as
  maintenance windows already name objects; ids differ between installations.
- **FR-008** `GET /dependencies/candidates?q=&limit=&exclude=` returns the objects that can be
  chosen, matched by a case-insensitive substring of the name, for the screens.
- **FR-009** Guide (en, pt-BR) says what can depend on what.

## Assumptions (chosen without the maintainer)

- Targets can be depended on, but cannot yet list dependencies of their own: they have no
  `depends_on` column, and a target already follows its host. Giving them one is a later,
  separate change (it needs a migration and a decision about their *quiet* behaviour).
  No migration is added by this spec.
- Local checks (defined on the host by its agent) can be depended on, and cannot list
  dependencies (they are read-only in the API, spec 003 FR-016).
- Storage by id for checks, so renaming a check or its host keeps the dependency.
- A host depending on one of its own non-host checks is a cycle (the check depends on the host)
  and is refused.
- Maintenance in a dependency's window silences its dependents, as it already does for hosts.
- A dependency set on a host's own (host) check is refused with `depends_on_host_check`: the
  host's state follows the host's dependencies, so the one on the check would be ignored. One
  already stored keeps loading, and a save that leaves it as it is is accepted.
