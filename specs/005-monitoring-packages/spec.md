# Feature Specification: Monitoring Packages

**Feature Branch**: `005-monitoring-packages`

**Created**: 2026-10-16

**Status**: Draft

**Input**: User description: "Monitoring packages: ready monitoring per kind of system, deciding
which series are collected and kept, which charts a host shows and which thresholds alert, with
values that work on installation; and Proxmox VE awareness, the hypervisor first."

**Decisions this spec builds on**: ADR-0003 (a curated set of about 150 series per host; the
package model is this spec), ADR-0005 (thresholds and their severities ship with the packages;
Proxmox guests depend on their node automatically, following migrations), ADR-0008 (the host's
package decides which collectors the agent runs and which series it keeps), ADR-0011 (the budget is
set for the Essential package; larger packages show their cost before they are applied), ADR-0010
(package thresholds are written in PromQL internally; users never need it). Spec 002 provides the
threshold engine with no thresholds of its own; spec 003 provides the agent with a fixed Essential
set; spec 004 shows a fixed set of host charts. This spec replaces those fixed sets with packages.

## Clarifications

### Session 2026-10-17

- Q: Which packages ship in v1? → A: Linux and Proxmox VE only. They cover what the agent already
  collects and the maintainer's own lab; database (PostgreSQL, MySQL) and container (Docker)
  packages come after v1 with no change to what exists.
- Q: How does a host get its package? → A: Automatically, from what its agent or exporter reports
  (the operating system and the services found: a host running the Proxmox VE services gets the
  Proxmox package), with a manual override by an administrator that the automatic choice never
  undoes.
- Q: Does Epiak read the Proxmox API itself, or collect from the community exporter? → A: It reads
  the API itself, with a read-only token: node and guest state, storage use, the age of each
  guest's last backup and which node each guest runs on. Nothing else is installed.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A Linux host is monitored well with no tuning (Priority: P1)

An administrator installs the agent on a Linux server. Without choosing anything, the host gets the
Linux package: the series that matter, the charts of its page, and thresholds that alert on what
usually goes wrong (a filesystem filling, memory exhausted, a failed systemd unit, a disk with
errors). A week later nothing has alerted for no reason, and the one disk that filled was caught at
90%.

**Why this priority**: most hosts are Linux, and Principle V asks for the basics to work with
defaults and without documentation.

**Independent Test**: on the lab VM with the agent, fill a filesystem past 90% and stop a systemd
unit: two incidents with clear names and the right severities; nothing else alerts over a day of
normal use.

**Acceptance Scenarios**:

1. **Given** a new Linux host with the agent, **When** it connects, **Then** it is assigned the
   Linux package, and its page shows the package's charts.
2. **Given** the Linux package, **When** a filesystem passes 90% for 5 minutes, **Then** a medium
   incident opens naming the host and the mount point.
3. **Given** the Linux package, **When** a systemd unit fails, **Then** a high incident opens naming
   the unit, and resolves when the unit runs again.
4. **Given** a host with an exporter instead of the agent, **When** it is attached to the host,
   **Then** the same package applies to its series.

---

### User Story 2 - The hypervisor, its guests and its storage (Priority: P1)

An administrator adds a Proxmox VE cluster once, with an API token. Epiak shows its nodes, the
guests on each, the storage pools and the last backup of each guest. When a node goes down, its
guests are impacted, not alerted one by one; when a guest migrates, its dependency follows. A
storage pool filling and a guest whose backup is two days old open incidents.

**Why this priority**: hypervisor awareness is in the v1 scope of the constitution, and ADR-0005's
headline case (a node down with its guests, one message) needs the guest-to-node dependencies.

**Independent Test**: against the lab cluster, add it read-only; migrate a guest and see its
dependency move; stop a node's API (or block it) and see one incident with the guests impacted.

**Acceptance Scenarios**:

1. **Given** a Proxmox VE cluster address and a read-only API token, **When** an administrator adds
   it, **Then** its nodes appear as hosts, and its guests as hosts that depend on their node.
2. **Given** a guest that migrates to another node, **When** Epiak next reads the cluster, **Then**
   the guest depends on its new node, with no change by hand.
3. **Given** a node that stops answering, **When** its guests stop too, **Then** one incident opens
   on the node with the guests impacted.
4. **Given** a storage pool past 85%, or a guest whose last successful backup is older than the
   package's limit, **When** the condition holds, **Then** an incident opens naming the pool or the
   guest.

---

### User Story 3 - Adjust a package for one host or for all (Priority: P2)

A database server's memory is always at 95% by design. The administrator raises the memory
threshold for that host only, and turns off the swap threshold for all hosts.

**Why this priority**: defaults never fit everyone; ADR-0005 makes every threshold adjustable or
removable.

**Independent Test**: change a threshold for one host and see only that host's behavior change;
disable one for the package and see it stop everywhere.

**Acceptance Scenarios**:

1. **Given** a package threshold, **When** an administrator changes its value, duration or severity
   for one host, **Then** that host uses the new value and the others keep the package's.
2. **Given** a package threshold, **When** it is disabled for the package, **Then** no host of the
   package alerts on it, and its open incidents resolve.
3. **Given** a host with changes of its own, **When** a new Epiak version updates the package,
   **Then** the host keeps its changes and receives the package's other changes.

---

### User Story 4 - Know the cost before applying a larger package (Priority: P3)

An administrator wants every network interface of a router-like host, beyond what the Linux package
keeps. Before applying the larger package, Epiak shows how many more series it will store and what
that costs on disk over the retention.

**Why this priority**: ADR-0011 requires showing the cost of larger packages before they apply;
most users never need it.

**Acceptance Scenarios**:

1. **Given** a host and a package with more series, **When** the administrator chooses it, **Then**
   Epiak shows the series count before and after and the disk projected for the retention, and
   asks for confirmation.

---

### Edge Cases

- A host matches no package (an appliance with ping only): it keeps ping and checks; nothing is
  assigned.
- A package's threshold refers to a series the host does not send (no swap): it never fires, and
  the host page leaves the chart out.
- The Proxmox API is unreachable but the nodes answer ping: the cluster's state is marked "no data",
  and the dependencies already known stay as they were until it returns.
- A guest renamed in Proxmox keeps its host and its host's name: the name of a host is its identity
  in Epiak (its checks, history and dependencies hang from it), the guest is found again by its
  `proxmox.vmid`, and a person renames the host with the rename tool (spec 036). This is intended.
- A guest is removed in Proxmox: its host leaves Epiak with its history kept, as when a host is
  removed by hand.
- A guest also runs the agent: one host, with both the agent's series and the hypervisor's view.
- The agent's collectors change with the package: the agent applies the new set without a restart,
  and the series it no longer sends end as stale.

## Requirements *(mandatory)*

### Functional Requirements

**Packages**

- **FR-001**: A package MUST define: the collectors an agent runs, the series kept (from an agent
  or an exporter), the charts of the host page, and the thresholds with their default values,
  durations, margins and severities.
- **FR-002**: v1 MUST ship two packages: Linux and Proxmox VE.
- **FR-003**: A host MUST be assigned a package automatically from what its agent or exporter
  reports (the operating system and the services found). An administrator MUST be able to choose
  another package for a host; the automatic choice MUST never undo that choice, and the host MUST
  show which of the two decided its package.
- **FR-004**: Packages MUST ship inside the Epiak binary and be updated with it; a host's own
  changes MUST survive an update of its package.
- **FR-005**: Each threshold of a package MUST be adjustable (value, duration, margin, severity) or
  disabled, for the package or for one host (ADR-0005).
- **FR-006**: Before a package with more series than the host's current one is applied, Epiak MUST
  show the series count before and after and the disk projected for the retention (ADR-0011).
- **FR-007**: The agent MUST run only the collectors of its host's package and keep only its
  series, applying a change of package without a restart (ADR-0008).

**Proxmox VE**

- **FR-008**: Administrators MUST be able to add a Proxmox VE cluster with its address and a
  read-only API token, which is a secret (Principle VI). Epiak MUST read the Proxmox API itself,
  for collection and for the guest-to-node placement; no exporter is installed.
- **FR-009**: Nodes and guests MUST appear as hosts, with each guest depending on its node; a
  migration MUST move the dependency within one read of the cluster.
- **FR-010**: The Proxmox package MUST cover node state, guest state, storage pool usage and the age
  of each guest's last successful backup, with thresholds for each.
- **FR-011**: Guests removed from the cluster MUST leave Epiak as removed hosts do, once three reads
  in a row lack them; guests added MUST appear with no action.

**Budget**

- **FR-012**: At the standard profile with the Linux package, Epiak MUST stay within ADR-0011 and
  ADR-0013; the benchmark MUST use the packages' real series instead of the synthetic Essential
  set.

### Key Entities

- **Package**: a named definition shipped with Epiak: collectors, kept series, charts, thresholds.
- **Package assignment**: which package a host uses, and how it was chosen.
- **Override**: a host's own change to one threshold of its package.
- **Proxmox cluster**: an address and a sealed token; its nodes, guests and storage, read on an
  interval.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A Linux host with the agent is fully monitored, charts and thresholds, within 2
  minutes of the install, with no choice made.
- **SC-002**: Over a week of normal use on the lab, the Linux package opens no incident that a
  person would call a false alarm.
- **SC-003**: A Proxmox node outage with its guests produces one incident and one message.
- **SC-004**: A guest migration moves its dependency within one read of the cluster (default 1
  minute).
- **SC-005**: The Linux package keeps about 150 series per host (ADR-0003), and the standard
  profile stays within the budget with it.

## Assumptions

- Thresholds are written by the packages in PromQL (ADR-0010); users adjust values, never queries.
  Free PromQL thresholds stay on the backlog.
- The Proxmox token is read-only: Epiak never changes the cluster in this spec.
- Other hypervisors (VMware, Hyper-V, XCP-ng) are out of scope for v1.
- Database (PostgreSQL, MySQL) and container (Docker) packages come after v1.
- Packages are configuration: they appear in the configuration export with the host's overrides.
