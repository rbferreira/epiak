# Research: Monitoring Packages

Decisions for the plan of spec 005, each with what was considered. Measurements are from the lab
(three Proxmox VE 9.2 nodes, 24 guests, the agents installed on 2026-10-17) unless said otherwise.

## R1. A package belongs to a source, not only to a host

**Decision**: two kinds of package source.

- A host's **own source** (its agent, or an exporter attached to it) gets one host package:
  `linux` or none. This is the package FR-003 assigns automatically and an administrator can
  override.
- A **Proxmox VE cluster** brings the `proxmox` package to everything it reads: its nodes, its
  guests and its storage pools. A host can be read by a cluster and also run the agent: one host,
  two sources, the charts and thresholds of both (spec edge case "a guest also runs the agent").

**Rationale**: the spec's own edge cases need a guest with an agent to keep both views; one package
per host would force a choice between "Linux" and "Proxmox guest" that is not real. Measured: the
node's view of a container's CPU comes only from the API, and the container's filesystems only from
its agent.

**Alternatives**: one package per host, with a "Proxmox node" package that extends Linux (rejected:
a guest with an agent would lose one view); thresholds global as in spec 002 (rejected: FR-005 needs
per-host values).

## R2. Packages are YAML files embedded in the binary

**Decision**: `internal/packages/defs/linux.yaml` and `proxmox.yaml`, embedded with `go:embed` and
loaded at start. Each declares its collectors, the series it keeps, its host charts and its
thresholds ([contracts/package-format.md](contracts/package-format.md)). The package's thresholds
are installed with `thresholds.Store.Define` at start, which already keeps a user's adjustments and
updates the rest (FR-004).

**Rationale**: a reviewer reads a package as one file; a new package (PostgreSQL, after v1) is a
new file, not new code; the version of a package is the version of Epiak.

**Alternatives**: Go literals (harder to read and to compare); packages as user files (out of scope
in v1, and every installation would drift).

## R3. The Linux package keeps about 90 series per host

**Decision**: from the measurements of [research-notes.md](research-notes.md), checked by the
package test against the lab VM's recorded series (2 cores, 3 real filesystems, 3 whole disks, 2
physical interfaces):

| Family | Kept | Series on the lab VM |
|---|---|---|
| CPU | per core, modes `idle`, `user`, `system`, `iowait`, `steal` | 10 |
| Memory | total, available, free, buffers, cached, swap total, swap free | 7 |
| Filesystems | real filesystems only; size, available, inodes total and free, read-only, device error | 18 |
| Disks | whole disks only; read and written bytes, reads and writes completed, I/O time | 15 |
| Network | physical interfaces only; bytes, errors and drops in and out | 12 |
| Load, boot time, processes | as now | 6 |
| Pressure | as now | 5 |
| Collector success | one per collector | 8 |
| Epiak's own (version, buffer, checks) | as now | 11 |
| Failed systemd units | Epiak's collector: none when all is well | 0 |

92 on the lab VM, against 349 with the fixed Essential set; ADR-0003 assumed 150, so a host with
more cores, disks or interfaces stays inside the budget.

- **CPU per core is kept**, not summed per mode: Grafana dashboards built for node_exporter expect
  the `cpu` label (Principle IV), and the five modes are what the charts and thresholds read.
- **Virtual interfaces** are dropped by name (`lo`, `veth*`, `docker*`, `br-*`, `virbr*`,
  `vmbr*`, `tap*`, `fwbr*`, `fwln*`, `fwpr*`, `cali*`, `flannel*`, `cni*`, `tailscale*`, `wg*`).
  On a Proxmox node the `vmbr` bridges carry the guests' traffic, which the cluster's own series
  already count per guest.
- **Partitions** are dropped when their disk is kept: `sda1` goes, `sda` stays; `dm-*`, `loop*`
  and optical drives go.

## R4. The agent applies its package from the server, without a restart

**Decision**: a new request on the existing stream, `package` ([contracts/agent-protocol.md](contracts/agent-protocol.md)):
the package's id and version, its collectors and its keep rules. The agent:

1. builds a node_exporter collector with only those collectors (node_exporter caches each
   collector's instance by name, so building a new set is cheap and safe);
2. drops, before sending, every series no keep rule matches (ADR-0008);
3. stores the last package in its state directory, so a restart before the server is reachable
   keeps it.

Until it gets its first package, an agent sends the fixed Essential set, as in spec 003; the server
sends the package right after the hello, so a new host has it within seconds (SC-001), and no copy
of the Linux rules lives in the agent to drift from the server's. A host with no package (an
administrator's choice) gets an empty package: the agent sends only its heartbeat and its checks.

**Alternatives**: filter on the server at ingestion (rejected by ADR-0008: the network and the
host's CPU would carry what is dropped); restart the agent on a change (rejected by FR-007).

## R5. Exporters get the same keep rules at scrape

**Decision**: a target attached to a host of the `linux` package gets the package's keep rules
added to its filter at scrape time; its own filter still applies. An exporter that is not
node_exporter keeps everything, as now: the package's rules only name node_exporter's families.

## R6. Choosing a host's package automatically

**Decision**: the agent, or a target whose series are node_exporter's, means `linux`; anything else
means no package. The choice is recomputed when a source appears or disappears, and never replaces
an administrator's choice (FR-003). The host shows `package` and `package_chosen_by`
(`auto` or `admin`).

A Proxmox node is a Linux host whose agent also reports that the Proxmox VE services run
(`pveproxy`). The agent adds that to its heartbeat (`services`), and the host page offers to add its
cluster when none reads it yet. This is the example of FR-003 without a third package.

## R7. Thresholds per host

**Decision**: a host's value of a package threshold is the package's, unless the host has an
override: value, duration, margin, severity, or disabled (FR-005). Overrides live in their own
table and survive an update of the package (FR-004). The evaluator already gets one result per
series with a `host` label; it now:

- keeps only the series of hosts whose sources carry the threshold's package;
- uses the host's override when there is one;
- closes an open incident when the threshold is disabled for its host or for the package.

**The package thresholds** (values from the spec, ADR-0005 and the lab's week):

| Package | Threshold | Default | Severity |
|---|---|---|---|
| linux | Filesystem used, per mount | > 90% for 5 min | medium |
| linux | Inodes used, per mount | > 90% for 10 min | medium |
| linux | Memory available | < 5% for 10 min | high |
| linux | Swap used | > 80% for 15 min | medium |
| linux | CPU busy | > 95% for 15 min | medium |
| linux | A systemd unit failed | for 1 min | high |
| linux | Filesystem device error or read-only | for 1 min | high |
| proxmox | Node offline in the cluster | for 1 min | critical |
| proxmox | Storage pool used | > 85% for 10 min | medium |
| proxmox | Last successful backup of a guest | older than 48 h | medium |
| proxmox | A guest set to start at boot is stopped | for 5 min | high |

The agent's clock skew is not among them: it is kept per agent in the database, not as a series,
and the host page already shows it (spec 003).

One threshold per condition: two thresholds on the same series (medium at 90%, critical at 97%)
would be two objects and two incidents for one disk. Raising the severity of one incident as a value
gets worse is on the backlog with escalation (ADR-0005).

**How an incident of a package threshold is named**: today a threshold incident is named by the
threshold's name, the host and every label ("Disk usage · web1 · device=/dev/sda1 · fstype=ext4 ·
mountpoint=/"). With packages, the name is the host and the values of the threshold's `labels` only
("web1 · /var"), and what crossed is in the reason, coded with the threshold's id so that it reads in
the reader's language ("Sistema de arquivos em 91%, limite 90%"), as every reason since PR #12.

## R8. Host charts come from the packages

**Decision**: the server returns a host's charts with the host (`GET /hosts/{name}`, field
`charts`): an id, a unit and the PromQL of each series, with `$host` already filled and `$window`
left to the UI. The UI keeps only a title per chart id in its catalogs. The six charts of spec 004
move from `web/app/src/charts/host.ts` to `linux.yaml`; `proxmox.yaml` adds guest CPU, memory and
disk as the hypervisor sees them, and storage pools on a node.

A container's CPU chart reads the hypervisor's series when the cluster reads it, and the agent's
otherwise; the chart says which in its legend. (Since PR #11 the agent measures a container's CPU
from its cgroup, so both agree.)

## R9. Reading a Proxmox VE cluster

**Decision**: `internal/proxmox`, one reader per cluster, with a read-only API token (the built-in
`PVEAuditor` role), sealed like every secret (Principle VI):

| Every | Request | Gives |
|---|---|---|
| 60 s | `GET /cluster/resources` | nodes, guests (with their node), storage pools: state and usage |
| 15 min | `GET /nodes/{n}/storage/{s}/content?content=backup` for each storage holding backups | the last backup of each guest |
| 15 min | guest addresses: `GET /nodes/{n}/lxc/{id}/interfaces`, `GET /nodes/{n}/qemu/{id}/agent/network-get-interfaces` | the address a guest is pinged at |

The first task measures these requests on the lab cluster (24 guests) and the reader's CPU; the
standard profile's simulated cluster (R12) keeps it inside the budget.

**Series** use the names of the community exporter, so its dashboards keep working (Principle IV):
`pve_up`, `pve_cpu_usage_ratio`, `pve_cpu_usage_limit`, `pve_memory_usage_bytes`,
`pve_memory_size_bytes`, `pve_disk_usage_bytes`, `pve_disk_size_bytes`,
`pve_network_receive_bytes`, `pve_network_transmit_bytes`, `pve_guest_info`, `pve_node_info`,
`pve_storage_info`, with its `id` label (`qemu/104`, `node/pve2`, `storage/pve1/local-lvm`).
Epiak adds the `host` label and one series of its own:
`pve_guest_last_backup_timestamp_seconds`. About 15 series per guest and 6 per storage pool.

**TLS**: Proxmox ships a self-signed certificate. The cluster's form takes its fingerprint on first
contact and pins it, as the agent's install does (spec 003); a certificate authority can be given
instead.

## R10. Nodes and guests as hosts

**Decision**: the reader keeps the inventory in step with the cluster, through `inventory` as any
other change (audit, events):

- A node becomes a host named as in Proxmox; a guest, a host named by its Proxmox name, made a
  valid host name. Two guests with one name become `name-104` and `name-105`.
- A host that already exists with that name, or that address, is **adopted**, not duplicated: the
  lab's `coolify` and `pve2` hosts, added by hand on 2026-10-17, keep their checks, agents and
  history, and gain the cluster's view.
- A guest depends on its node, and the dependency follows a migration at the next read (FR-009).
  The reader owns that dependency only; one added by hand stays.
- A guest with an address gets a ping check, which makes its state; a guest without one (no guest
  agent, no static address) takes its state from the cluster: running is up, stopped is down when
  it starts at boot, and in maintenance otherwise (a guest stopped on purpose is not a problem).
- A guest removed from the cluster is removed from Epiak, its history kept (FR-011), if the reader
  created it; an adopted host only loses the link.
- While the API does not answer, the cluster's objects are "no data" and nothing is added, moved or
  removed (spec edge case).
- When a node comes back, its ping answers before the next read: until then the cluster still
  shows its guests as not running and its offline series. So a guest whose state comes from the
  cluster must fail for two reads again (release time of 2 × the cluster's interval), and a
  threshold held by its host must cross for its duration again (release time = its `for`), before
  either opens an incident of its own (spec 002 FR-013, as the agent does). Found by T021 on
  2026-10-26: each node's return opened two incidents that closed within 15 seconds.

## R11. The cost of a larger package (FR-006)

**Decision**: `GET /hosts/{name}/package-preview?package=…` answers the host's series now (counted
in the TSDB), the series the other package would keep (its rules applied to the host's last
complete set of series from the agent), and the disk over the retention with the formula of
ADR-0011. The host form asks for confirmation when the number grows. With the two packages of v1,
this shows when a host goes from no package to `linux`; it is ready for larger packages after v1.

## R12. The benchmark measures the packages (FR-012)

**Decision**: the agent simulator of the benchmark (`bench/agentsim`) sends the Linux package's
series, generated from `linux.yaml` and the lab VM's device counts, instead of the fixed Essential
set; and the standard profile adds one simulated Proxmox cluster of 10 nodes and 200 guests
answering `/cluster/resources`. The ADR-0011 limits stay as they are.

## R13. Export and import

**Decision**: the configuration file (spec 002) gains each host's package choice when an
administrator made it, each threshold override, and each Proxmox cluster without its token (a
secret, Principle VI), which an import asks for.
