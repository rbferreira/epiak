# Feature Specification: One Object From Several Sources

**Feature Branch**: `matching`

**Created**: 2026-11-16

**Status**: Draft

**Input**: Issue #115, "One object from several sources". A machine can be known to Epiak from
several places at once: an agent on it, a plugin that reads its hypervisor, a person who added it by
hand. Each source makes its own host, so the one machine shows up twice.

**Decisions this spec builds on**: ADR-0017, section "One object from several sources (issue
#115)", follow-up 4. Specs 005 (the Proxmox VE reader), 012 (the Coolify reader), 067 (plugins) and
003 (the agent protocol). No new ADR: everything here is decided there.

## User Scenarios & Testing

### User Story 1 - Equal name and address link by themselves (P1)

**Acceptance Scenarios**:

1. **Given** a host `web-1` at 192.0.2.10, **When** a plugin finds an object named `web-1` at
   192.0.2.10, **Then** it reads that host (no second host) and the audit log says so.
2. **Given** two hosts that turn out, once an agent has reported its hostname, to carry the same
   name and the same address, **Then** they are joined into one host and the audit log says so.
3. **Given** the same name but another address, or the same address and another name, **Then**
   nothing is linked: a suggestion appears.

### User Story 2 - Suggestions wait for an administrator (P1)

**Acceptance Scenarios**:

1. **Given** an agent host and a plugin host that report one `machine-id`, **Then** a suggestion
   exists, on both hosts' pages and in *Suggested matches*, and the hosts stay two.
2. **Given** a suggestion, **When** an administrator confirms it, **Then** the hosts become one that
   keeps the agent's and the plugin's view, checks and history; **When** they dismiss it, **Then** it
   is gone and never comes back.
3. **Given** a MAC address reported by two objects of one source (a cloned VM), **Then** it never
   produces a suggestion on its own.
4. Matches by name alone, by address alone, by a MAC address or by `proxmox.vmid` (inside one
   cluster) are suggestions too.

### User Story 3 - Undo (P2)

**Acceptance Scenarios**:

1. **Given** a joined host (by itself or confirmed), **When** an administrator undoes the link,
   **Then** the host is split back: the plugin object has a host of its own again. A link Epiak
   made by itself is not made or suggested again; a link an administrator confirmed is suggested
   again, so it can be joined once more (for instance keeping the other name, #279), but the
   matching never joins it by itself. Only "not the same" dismisses a pair. Linking and undoing are audited.

### User Story 4 - What exists keeps working (P1)

1. Hosts the built-in readers adopted keep their sources; the built-in Proxmox VE and Coolify
   readers still adopt on name or address, as today.
2. An agent from before this version works unchanged; it just offers no identifiers.

## Requirements

- **FR-001** Every source carries identifiers: a plugin's object through `identifiers`, `name` and
  `addresses`; the agent through a new, optional `identity` in its heartbeat (`machine_id`,
  `hostname`, `macs`), sent with the services (at start and hourly); a host by hand through its
  name and address.
- **FR-002** Plugins adopt an existing host only when name **and** address equal. A name only, or an
  address only, is a suggestion.
- **FR-003** Name and address equal, with the other source a plugin-made host, is linked by itself
  (after a plugin discovery and after an agent reports); audited as `host.match.link` with
  `auto: true`.
- **FR-004** Suggestions: an equal `machine-id`, MAC address or namespaced identifier (`proxmox.vmid`
  with the same `proxmox.cluster` scope), an equal name, or an equal address. An identifier that two
  objects of the same source carry is ambiguous and ignored.
- **FR-005** `GET /host-matches` lists suggestions and the links that can be undone;
  `POST /host-matches/confirm` and `/dismiss` decide a suggestion; `DELETE /host-matches/links/{id}`
  undoes a link. Administrator only; every write audited (`host.match.link`, `host.match.dismiss`,
  `host.match.undo`).
- **FR-006** The host page shows the suggestions and links that concern it; *Suggested matches*
  lists all, on the Hosts screen. Texts in English and Brazilian Portuguese.
- **FR-007** A link keeps the kept host's name, address, checks, agent and history, gives it the
  plugin's object (view and cluster state), and dependencies move to it. Undo gives the object a
  host again, as the plugin would have made it.

## Assumptions

Choices made for the maintainer, who could not be asked.

1. **Where it lives.** *Suggested matches* is a panel on the **Hosts** screen, shown only when there
   is something to decide, and a section on the host's page. Not Insights (it reports; this asks for
   a decision), not Settings (nothing to configure). The decision is about hosts, so it sits with them.
2. **What is joined.** A plugin object's host is absorbed into another host; a host already read by
   a plugin, or one an agent runs on, is never the absorbed one, and the kept host must not be read
   by a plugin yet. A pair that cannot be joined this way (two plugin-made hosts, two plugins on one
   machine) is **not suggested**: a host has one plugin link today (spec 067), and giving it several
   is a larger change left for when a second plugin needs it. Agent, Proxmox VE and Coolify readers
   attach to a host that is kept, so they combine with a plugin freely.
3. **Built-in readers unchanged.** The Proxmox VE and Coolify readers keep adopting on name *or*
   address, as today; changing them waits for when they become plugins (#135, #136). They record
   no identifiers (a guest's `proxmox.vmid` matches only inside one `proxmox.cluster` scope, which
   only plugins state).
4. **Address-only is a suggestion**, as the task and the plugin rule say, although the ADR names
   strong identifiers and the name alone as the other cases.
5. **A machine-id shared by two agents** (a cloned install) is as ambiguous as a shared MAC, and is
   ignored the same way.
6. **History.** The absorbed host's own ping check and its state series are dropped (the kept host
   has its own); the plugin's view and cluster state continue on the kept host. Undo recreates the
   host as the plugin would have, with a fresh check.
7. **Not exported.** Dismissals and links are state (like a reader's link to its guests), not
   configuration: they are not in `internal/configio`, and a restored backup carries them.
8. Names and addresses compare ignoring case and surrounding spaces; MAC addresses are normalised
   to lower case with colons. At most 16 identifiers per object, 32 MACs per agent.
