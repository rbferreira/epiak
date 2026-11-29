# Feature Specification: Temperature

**Feature Branch**: `013-temperature`

**Created**: 2026-11-13

**Status**: Draft

**Input**: "Add temperature monitoring to the physical hosts. Containers and VMs show the
temperature of the host they run on, if possible."

**Decisions this spec builds on**: ADR-0008 (the agent embeds node_exporter), ADR-0010 (the query
API the UI reads), spec 005 (the Linux package: collectors, charts, thresholds, and the Proxmox
reader that keeps `hosts.proxmox_parent`). No new ADR: no structural decision changes.

## What the lab showed (read-only, 2026-11-13)

The Linux package already keeps `node_hwmon_(temp_celsius|chip_names)`, so sensors already reach
storage; nothing showed or watched them. On the maintainer's Epiak:

- Proxmox nodes report `coretemp`, `nvme`, `acpitz`/`pch_cometlake`, `iwlwifi_1` and, on Dell
  hardware, `dell_smm` and `dell_ddv`. Labels: `chip` (`platform_coretemp_0`,
  `thermal_thermal_zone0`, `wmi_bus_pnp0c14:06_...`), `sensor` (`temp1`...), and
  `node_hwmon_chip_names` maps `chip` to `chip_name` (`coretemp`, `acpitz`, `dell_smm`). The chip
  ids are too ugly to show; the chip name reads well.
- **Every LXC container repeated its node's sensors as its own** (`epiak`, `cloudflare`, `logs`,
  `vpn`, `app-node1/2/3` carried the same `coretemp` and `acpitz` values as their node;
  `app-node3` and `pve3` were identical to the decimal): many hosts for three machines.
- Garbage exists: `dell_smm` sensors reading `0` (`temp3`, `temp9`) beside real ones.

## User Scenarios & Testing

### User Story 1 - See and be warned about a physical host's temperature (P1)

1. **Given** a host whose agent reports sensors, **Then** its page has a "Temperature" chart, one
   line per kind of chip, and a "Temperature" fact: the processor's reading, else the hottest
   sensor.
2. **Given** a host with no sensors, **Then** neither appears (no empty box, no "n/a").
3. **Given** the hottest valid sensor stays above 85 °C for 5 minutes, **Then** a high incident
   opens; above 95 °C for 1 minute, a critical one.
4. **Given** a sensor reading 0 or above 150 °C, **Then** it is in no chart, number or threshold;
   a host with only such readings behaves as one without sensors.

### User Story 2 - A guest shows its host's temperature (P1)

1. **Given** a container on node `pve1`, which has an agent with sensors, **Then** the
   container's page shows "Host temperature: pve1 · 54 °C", linked to `pve1`.
2. **Given** an object on a VM on a node, **Then** the walk goes object, VM, node, and shows the
   nearest machine that has sensors.
3. **Given** nothing up the chain has sensors (a node with no agent), **Then** nothing is shown.
4. **Given** the node is hot, **Then** the incident is the node's: no guest has a threshold or an
   incident for it.

## Requirements

- **FR-001** The Linux package has a `temperature` chart (unit `celsius`): per `chip_name`, the
  hottest sensor with a valid reading.
- **FR-002** It has thresholds `temperature_high` (> 85 °C, 5 min, high) and `temperature_critical`
  (> 95 °C, 1 min, critical) on the hottest valid sensor of the host, adjustable like any
  threshold. A host without sensors has no series, so nothing opens.
- **FR-003** A valid reading is above 0 and below 150 °C, in the chart, the number and the
  thresholds.
- **FR-004** An agent running in a container sends no `node_hwmon_*` series (detection: the one the
  CPU already uses, `inContainer`). The node's own agent reports them once.
- **FR-005** `GET /hosts/{name}` carries `hosted_on`: the machines the host runs on, nearest
  first, from the Proxmox reader's link, walked up with no fixed depth (a cycle or 16 levels stop
  it); absent when none. The UI reads the sensors through the query API.
- **FR-006** The host page's temperature fact is the host's own reading when it has sensors, else
  that of the nearest machine up `hosted_on` with sensors, labelled "Host temperature", naming
  and linking it. Nothing when none has. For information only.
- **FR-007** English and Brazilian Portuguese for every text; the guide in both languages.
- **FR-008** A Proxmox node is a physical host: its sensors come from an agent on it. Without one
  it has none (the Proxmox API does not expose them); the guide says so.

## Assumptions (the maintainer could not be asked)

- **A container's sensors are dropped at the agent, not hidden at the server.** Cheapest (no
  series stored once per container) and the only way a threshold cannot open one incident per
  container. History already stored under container hosts stays and goes stale. Exporters scraped
  directly are not filtered: that is the maintainer's explicit choice.
- **A VM's agent is left alone**: a VM has no real sensors, and one that reports some (a
  passed-through device) reports its own.
- **One threshold pair for every chip**, on the hottest valid sensor. A per-chip rule is not worth
  the complexity until needed; the sensor's own `temp_crit`/`temp_max` are not kept (more series
  per sensor for what fixed defaults serve).
- **The chart groups by chip kind** (`max by (chip_name)`): two NVMe drives or two sockets are one
  line, the hotter. Readable beats exact; Explore has every sensor.
- **No column in the host list**: most hosts have none and the list is already four numbers wide.
- **The parent link is `proxmox_parent`.** `inventory.HostedOn` is the one place that reads links;
  a reader of another platform (a Coolify reader is in progress elsewhere) adds its link there.
- **The threshold unit is the text `°C`**; unit text is free.
- The package version becomes 3 so agents pick the change up.
