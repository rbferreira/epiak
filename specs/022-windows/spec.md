# Feature Specification: Windows Package

**Feature Branch**: `022-windows`

**Created**: 2026-11-13

**Status**: Draft

**Input**: User description: "Monitor Windows machines, first step: a monitoring package for the
community windows_exporter, attached as a collection target, with charts and thresholds like the
Linux package's. The native Windows agent stays out of scope. Also: a host watched by ping only
shows package 'None'; say what is true."

**Decisions this spec builds on**: ADR-0008 (the agent is Linux only for now; Windows and macOS
agents are backlog and need their own ADR, not decided here); ADR-0011 (the series count per host
is the cost that matters); spec 001 (collection targets), spec 005 (monitoring packages), spec 013
(temperature). No new ADR: this adds a package file, it does not change a decision.

## The problem

Epiak already scrapes Prometheus exporters, and a package makes a host's series small and gives it
charts and thresholds. The only host package is Linux's, written for node_exporter's names. A
Windows machine running `windows_exporter` can be attached today as a target, but it gets no
package: every series it exposes is stored (about 4,000 on a real machine), no chart on its page, no
threshold, and nothing in the overview's CPU, memory and disk columns.

Separately, a host watched only by ping shows "Package: none" on its page, and "None" in the
package choice. That reads as something missing; it is a host with nothing to package.

## User Scenarios & Testing

### User Story 1 - A Windows host gets a package by itself (P1)

An administrator installs `windows_exporter` on a Windows machine and adds a target for it
attached to the host. Within a minute or two the host's page says "Package: Windows (chosen by
Epiak)", stores about 80 series instead of about 4,000, and shows CPU, memory, filesystems, disk,
network and uptime. The overview's table and
gauges show its CPU, memory and fullest disk like any host's.

**Acceptance**:
1. Given a host with a target whose series include `windows_system_boot_time_timestamp`
   and no agent, the automatic pass chooses `windows`; with an agent or node_exporter series it
   still chooses `linux` (FR-001).
2. Given a scrape body of `windows_exporter`, the package keeps only what its charts and
   thresholds read, with the noise left out: partitions without a drive letter, tunnel and
   driver-layer network adapters, loopback, service states other than "stopped", routinely stopped
   services (FR-002, FR-003).
3. Given kept series, every chart's query returns the numbers it should, and every threshold fires
   on the unhealthy host and stays quiet on the healthy one (FR-004, FR-005).

### User Story 2 - A ping-only host says so (P2)

A host with only ping checks and no agent shows "Package: ping only"; with other checks and no
agent, "checks only". With an agent and no package it still says "none", since the agent sends
everything. The package choice's "None" option reads the same way.

## Requirements

- **FR-001**: Automatic choice: agent or node_exporter series mean `linux`; otherwise
  windows_exporter series (`windows_system_boot_time_timestamp` with a `host` label) mean
  `windows`; otherwise none. An administrator can choose `windows` or `linux` by hand.
- **FR-002**: `internal/packages/defs/windows.yaml`, `source: host`, no collectors (there is no
  agent). Keep rules for CPU (idle, user, privileged), memory, logical disks (not
  `HarddiskVolume*`), network (physical adapters), services (the roles that matter on a server: stopped state and automatic start
  mode only), uptime and queue length, OS info and collector success.
- **FR-003**: About 80 series for a server, under a fiftieth of what a real machine offers (about 4,000).
- **FR-004**: Charts under the Linux package's ids where the meaning is the same (`cpu`, `memory`,
  `filesystems`, `disk`, `network`), plus `uptime`. Chart ids may repeat between
  two host packages, since a host has one; they may not repeat between a host package and a
  Proxmox or Coolify one.
- **FR-005**: Thresholds with the Linux package's defaults where the meaning is the same:
  `filesystem_used`, `memory_available`, `cpu_busy` and `service_stopped` (a service that starts by itself is stopped for five minutes, high).
- **FR-006**: The overview's CPU, memory and disk numbers, the fleet's "last data" time, the
  CPU-of-the-busiest chart read windows_exporter's series too.
- **FR-007**: "No package" is worded by what the host has: "ping only", "checks only", else
  "none" (User Story 2). Both languages.
- **FR-008**: Guide pages in English and Brazilian Portuguese.

## Assumptions

Written for the maintainer, who could not be asked:

1. **windows_exporter 0.32 or later.** The CPU is `windows_cpu_time_seconds_total` and the boot
   time `windows_system_boot_time_timestamp`; earlier releases named them differently. The guide
   says so. The names and label shapes were checked against a real machine (a Windows 11 VM
   running 0.32.1); the fixture's values and service names are invented.
2. **No temperature.** 0.32.1 has no thermal collector, so the package has no temperature chart
   or threshold; a virtual machine shows its host's temperature through the hosting chain.
2. **Services are an allowlist.** windows_exporter sends 13 series for each of the 245 services
   of a Windows 11 machine, with the same cost whether a service is stopped or not, and keep
   rules cannot filter by value. Keeping them all would be about 490 series, five times the
   Linux package (ADR-0011); a list of the roles that matter on a server (event log, spooler,
   time, WinRM, DNS, DHCP, file sharing, firewall, scheduler, remote desktop, IIS, SQL Server,
   MySQL, PostgreSQL, Docker, Hyper-V, domain services, SSH, windows_exporter) keeps about 40.
   Any other service is invisible to the `service_stopped` threshold. A fuller or configurable
   list is a later version of the package.
3. **No pagefile, load or inode thresholds.** Windows has no load average or inodes; the
   pagefile's meaning differs enough to leave for a later version.
4. **No `load` chart.** `windows_system_processor_queue_length` is kept for the explore screen but
   not charted: its meaning is not the load average's.
5. **"Ping only" wording** is decided on the host page from the host's check types and agent, not
   from the server: a host with ping checks only and no agent is "ping only", with any other check
   and no agent "checks only". A host with an exporter target whose series are not recognised
   would also read "ping only" if it has only pings; accepted, it has no package to speak of
   either.
6. **Package preview** (the cost of switching packages) estimates from the lab VM's Linux series,
   so for a Windows host it is exact only when moving from none; accepted.
