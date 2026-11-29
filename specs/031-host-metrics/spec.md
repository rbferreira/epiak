# Feature Specification: Host Metrics in View

**Feature Branch**: `host-metrics`

**Created**: 2026-11-14

**Status**: Draft

**Input**: Issue #182, the maintainer: "why do I have the impression that we collect a ton of items
and only show the user one metric or another?" Measured in production: a Linux host stores 60
metric names (131 series) and its page charts 12.

**Decisions this spec builds on**: spec 005 (packages: charts, keep rules, thresholds), spec 004
(the host page), spec 026 (uniform chart cards), ADR-0010 (the Prometheus-compatible query
API), ADR-0014 and `docs/design/DESIGN.md`. No new ADR, no migration: charts are package data,
the new view reads the existing query API.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - What the package keeps is charted (Priority: P1)

An operator opens a Linux host and finds, besides CPU, memory, filesystems, disk, network,
temperature and load, the charts for swap, inodes, disk busy time, disk health, network errors
and drops, pressure, processes, CPU split by mode, memory split and uptime. A host with no swap,
no SMART data or no pressure files shows no empty card for them. The Windows and Proxmox VE
packages gain their equivalents.

**Independent Test**: for each package, every metric its keep rules name (except the info and
bookkeeping ones listed in the plan) is read by a chart or a threshold.

### User Story 2 - The charts are in sections (Priority: P1)

With about twenty charts the page needs structure: Overview, Storage, Network, Pressure and
processes. A section with no chart that has data is not drawn, heading included.

### User Story 3 - Every metric of a host is listed (Priority: P1)

A tab-like section on the host page, "All metrics", lists every metric name the host has, grouped
by family (the name's prefix), with the series count, the current value when the metric has few
series, a small sparkline and a link to Explore with the query ready. Nothing that was collected
is hidden.

## Requirements

- **FR-001**: A package chart has an optional `group` (`overview`, `storage`, `network`,
  `pressure`; default `overview`), sent with the chart; the host page draws one section per group
  in that order, titled in both catalogs.
- **FR-002**: Linux charts added: `cpu_modes`, `uptime`, `memory_breakdown`, `swap`, `inodes`,
  `disk_util`, `disk_iops`, `disk_temperature`, `disk_errors`, `network_errors`, `network_drops`,
  `pressure_cpu`, `pressure_io`, `pressure_memory`, `processes`. Windows: `cpu_modes`,
  `disk_util`, `network_errors`, `network_drops`, `cpu_queue`, `services_stopped`. Proxmox VE:
  `pve_uptime`, `pve_state`, `pve_backup_age`.
- **FR-003**: Every expression uses `$window` for rates, clamps ratios that can overshoot, and has
  a unit of the package's `Units`. A chart whose metric the host does not have has no series and
  is left out by the page (the existing empty rule).
- **FR-004**: A test fails when a chart reads a metric no keep rule of its package keeps (host
  packages) or no known reader writes (Proxmox VE).
- **FR-005**: The all-metrics view takes the names from `/prometheus/api/v1/label/__name__/values`
  and `series` with `match[]={host="<name>"}`, never more than the API's limits; the host's
  series are fetched once and counted per name in the browser.
- **FR-006**: Each row links to `/explore` with `query=<name>{host="<host>"}`.
- **FR-007**: Titles of all new charts, sections and the view in both UI catalogs (`_zero` forms
  where counted); the guide (English and Brazilian Portuguese) lists the charts per package.

## Assumptions

- Spec number 031 and no migration, as the orchestrator assigned.
- No stacked series support is added to the chart (ADR-0009 one chart): the memory split is
  drawn as lines (apps, cache, buffers, free).
- Pressure is the kernel's "some" (waiting) and "full" (stalled) time, drawn as a ratio of wall
  time; a counter resets or an irregular scrape can overshoot, so it is clamped to 0..1.
- Metrics deliberately without a chart: `node_scrape_collector_success`,
  `node_textfile_scrape_error`, `node_hwmon_chip_names` (names the temperature chart),
  `node_disk_rpm`, `nic_watchdog_*`, `epiak_*` (checks have their own screens), the filesystem
  `readonly` and `device_error` (thresholds), `windows_os_info`,
  `windows_exporter_collector_success`, `windows_service_start_mode`. The all-metrics view shows
  them.
- Systemd failed units stay a threshold only; absent when none fail, a chart would be empty.
- A section heading is shown when at least one of its charts has data; the "no metrics" note
  stays for a host with none.
- The all-metrics view reads at most the API's series limit for one host; a host above it shows
  the names found and a note.
