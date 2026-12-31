# Monitoring packages and Proxmox VE

A monitoring package says, for one kind of machine, which series are worth keeping, which charts a
host's page shows and which thresholds open incidents. Epiak ships four:

- **Linux**: a host with Epiak's agent or a node_exporter target. About 90 to 120 series per host
  instead of the 350 or more a default node_exporter sends; the CPU, memory, filesystem, disk,
  network and load charts; the thresholds below.
- **Windows**: a host with a windows_exporter target; about 80 series instead of 4,000, the CPU, memory, drive, disk, network and uptime charts, and thresholds for space, memory, CPU and stopped services; see [Windows](windows.md).
- **Coolify**: the servers, applications, services and databases of a Coolify instance, read through its API; see [Coolify](coolify.md).
- **Proxmox VE**: the nodes and guests of a cluster Epiak reads through the cluster's API. It
  adds the guest and storage charts and the cluster's own thresholds to those hosts. A node or a
  guest that also runs the agent keeps its Linux package as well.

The package's keep rules apply wherever the series come from. An agent applies them itself; for a
collection target attached to the host, the server applies them to the exporter's node_* or windows_*
series before storing them, after the target's own filter, so a Windows host stores about 80 series
and not 4,000 whether or not it has an agent. Changing a host's package, by hand or by Epiak's
automatic choice, takes effect on its targets from their next collection, and the series that stop
being kept end cleanly. A target with no host, and Epiak's own, keep everything.

Every operation below is a REST call; an API token for scripts comes from `POST /api/v1/tokens`
and is shown once. Everything is also on the screens.

## A host's package

Epiak chooses the Linux package for a host whose agent or node_exporter reports a Linux machine.
The host's page says "Package: Linux (chosen by Epiak)"; an administrator can choose another one,
or none, which keeps every series the agent sends.

Before a change is applied the page shows what it costs: the host's series now and after, and the
disk they take over the five years of history. A change that adds series asks for confirmation.
The same numbers come from the API:

```sh
curl -H "Authorization: Bearer $TOKEN" \
  'https://epiak.example.com:8443/api/v1/hosts/web-01/package-preview?package=none'
# {"series_now": 104, "series_after": 362, "disk_now_bytes": 15888888, "disk_after_bytes": 55311108, "asks_confirmation": true}
```

To change it, send the host's version in `If-Match` (the `ETag` of `GET /api/v1/hosts/web-01`):

```sh
curl -X PATCH https://epiak.example.com:8443/api/v1/hosts/web-01 -H "Authorization: Bearer $TOKEN" \
  -H 'If-Match: 7' -H 'Content-Type: application/json' -d '{"package": null}'
```

`"package"` takes a package id (`"linux"`), `null` for none, or `"auto"` to give the choice back to
Epiak. The agent applies the change within a minute; series it stops sending go stale, and their
history stays.

## The host's charts and all its metrics

A host's page draws the package's charts in sections: **Overview**, **Storage**, **Network** and
**Pressure and processes**. A chart for something the host does not have (swap on a machine with
none, SMART on a virtual disk, pressure on a kernel without it: on the Red Hat family and on Alpine PSI is compiled in but off, and `psi=1` on the kernel command line turns it on) has no data and is not drawn, and a
section with no chart is not drawn either.

| Package | Overview | Storage | Network | Pressure and processes |
|---|---|---|---|---|
| Linux | CPU, CPU by mode (user, system, I/O wait, steal), memory, memory breakdown (programs, cache, buffers, free), swap, load, uptime, temperature | Filesystems, inodes, disk I/O, disk operations, disk busy time, disk temperature, disk health (reallocated sectors, CRC errors) | Traffic, errors, drops | CPU, I/O and memory pressure (PSI: the share of time something waited, and all of it stalled), processes running and blocked |
| Windows | CPU, CPU by mode (user, system), memory, uptime, services stopped | Drives, disk I/O, disk busy time | Traffic, errors, discards | Processor queue |
| Proxmox VE | CPU, memory, uptime, state | Guest disk, guest disk I/O, backup age, storage pools | Guest traffic | none |

Charts of rates are drawn per second and ratios from 0 to 100%; a ratio computed from a counter is
clamped, so a restarted counter or an irregular scrape does not draw a spike past 100%.

The **All metrics** choice next to the period lists every metric name the host has had in the last
day, by family (`node_disk`, `node_network`, `epiak`...), with its number of series, its value now
when it has four series or fewer, a sparkline of the last hour (a counter is drawn by how fast it
grows) and a link that opens the metric of that host in Explore. It is how to see what a package
keeps that has no chart, such as the SMART rotation speed, the per-collector success or a host's
own textfile metrics. It reads the query API (`/prometheus/api/v1/series` and two queries), at most
5,000 series, and the list has a filter by name.

## Temperature

The Linux package keeps the hardware sensors the kernel exposes (`coretemp`, `k10temp`, `nvme`,
`cpu_thermal` on a Raspberry Pi, and so on) and draws them on the host's page, one line per kind
of chip, using the hottest valid sensor of each. Next to the host's facts the page shows one
number: the processor's temperature when the machine reports it, otherwise its hottest sensor. A
machine with no sensors shows nothing.

- **Only the physical machine reports sensors.** A container sees its node's sensors, so an agent
  in a container leaves them out: otherwise every container on a hot node would report the node's
  temperature as its own and one hot node would open one incident per container. The node's own
  agent reports them once. A virtual machine has no real sensors.
- **A guest shows its host's temperature.** On the page of a Proxmox VE guest (and of anything that
  runs on a guest), the temperature row reads "Host temperature", names the machine it comes from,
  links to it and gives the reading. Epiak walks up from the guest (its node, then the node's own
  host if that is also a guest) to the first machine that has sensors. It is information only: the
  guest has no temperature threshold and opens no incident for it.
- **A Proxmox VE node needs an agent.** The Proxmox API does not expose temperatures. Install an
  Epiak agent on the node (a node is a physical host) to get its sensors, its chart and its
  thresholds, and so the temperature on every guest it runs.
- **Where to read the numbers.** The query API has them as `node_hwmon_temp_celsius` (labels
  `host`, `chip`, `sensor`) and `node_hwmon_chip_names` (`chip` to `chip_name`).

## System signals

Since version 6 of the Linux package, the agent also reads what a machine says about its own health
and node_exporter does not (spec 087). Nothing is installed or configured, and nothing is changed or
run to find out, except as said below. A host whose agent is older than this version keeps working:
its package simply lacks these collectors, the new thresholds stay quiet, and the host's health
checks say "the agent is older than this check".

- **Out of memory.** The kernel's `oom_kill` counter (`node_vmstat_oom_kill`). When the kernel log
  (`/dev/kmsg`) can be read, which needs no more than the agent already has as root, each kill is
  also a mark on the host's charts with the name of the program the kernel stopped and whether it
  was a container's memory limit or the whole machine. Only that name leaves the log; the rest of
  every line is never read or sent. Where the log cannot be read, the kill is noted without a name.
- **Clock.** `node_timex_sync_status`: whether the kernel believes its clock is synchronised.
- **Kernel faults.** `epiak_kernel_taint{flag}`, one series per fault flag set in
  `/proc/sys/kernel/tainted`: `machine_check`, `bad_page`, `oops`, `warning`, `soft_lockup`. A healthy
  host has none. The flags that only say how the machine is set up (a proprietary or out-of-tree
  module, as ZFS on a Proxmox node) are never reported.
  When the kernel log can be read, the agent also reads in it what each fault was: once from the
  beginning of the boot when it starts (a fault of the early boot is logged before the agent runs),
  then as the log grows. For each fault it sends the source file and line, the function, the
  kernel's release and up to 64 characters of the kernel's own sentence, reduced to plain
  characters; a line a process wrote into the log is never taken for the kernel's. The incident
  then says what the kernel logged, and, when the machine restarted and the kernel logged the
  fault again, that a restart does not clear it. Where the log cannot be read, the incident names
  the flag only.
  A harmless fault that a kernel release logs at every boot keeps its incident open until another
  kernel is installed. An administrator can accept it on the incident's page ("Accept for this
  kernel"): the incident closes, and Epiak says nothing of that fault until the kernel logs another
  fault of the kind or another kernel is installed, when it is evaluated again. "Stop accepting",
  on the same page, takes it back.
- **Reboot required.** `epiak_reboot_required` is 1 when `/run/reboot-required` exists (Debian and
  Ubuntu) or when a newer kernel of the same flavor than the running one is installed, 0 when
  neither, and **absent** when the host cannot tell. Only the kernel is compared: unlike `needs-restarting -r` on the Red Hat family, a library or a service that was updated and not restarted does not count. The host's health checks then say so ("this
  system has no reboot-required marker and no kernel files to compare"), they do not say "no".
- **A clean or unclean shutdown.** The agent writes a small marker when the system stops it. After the
  machine starts again, a marker for the boot before means the shutdown was clean
  (`epiak_last_shutdown_clean 1`); none means it was not (`0`). The first start on a machine is a
  baseline and says nothing. A planned reboot is a mark on the charts and nothing more; only the
  unclean one opens an incident, for an hour. One weakness: an agent you stopped by hand and did not
  start again before a crash reads as clean.
- **Pending updates.** `epiak_updates_pending{kind="all"|"security"}` from `apt`, `dnf` (or `yum`) and
  `apk`, read from the lists the machine already has; Epiak never refreshes them (it reports how old
  they are, `epiak_updates_lists_timestamp_seconds`). The count is made by a simulation (`apt-get -s`,
  `dnf --cacheonly check-update`, `apk version -l '<'`) with fixed arguments, no shell and the lowest
  priority, in the background, only when the installed packages or the lists change on disk, at most
  every 30 minutes. Security updates are counted apart where the system says which they are (apt and
  dnf); on Alpine only the total is known. Other package managers are not read.
- **In a container** (an LXC of Proxmox, for one), the kernel is the node's: the agent sends no OOM
  counter, clock, fault flags or shutdown verdict, and says so; the node's own agent reports them. The
  container's own reboot marker and updates are sent.

About five series on a healthy host. Each of the seven rules above is a threshold like the others:
it can be turned off, given another value or severity, or changed for one host.

### Listening ports and the firewall

Two more collectors, `listeners` and `firewall`, send their data to the server rather than as
series. The agent reads `/proc/net/tcp{,6}` and `udp{,6}` and, **only for a port that is new**, which
program holds it (one walk of `/proc/<pid>/fd`; the program's name only, never its command line). It
reads the state of `ufw`, `nftables`, `firewalld`, `iptables`, `ip6tables` and `pve-firewall` from
systemd (on OpenRC, from `/run/openrc`: started, failed or neither), and a hash and a rule count of `/etc/ufw/*.rules` and `ufw.conf`, `/etc/default/ufw`,
`/etc/nftables.conf`, Alpine's `/etc/nftables.nft` and `/etc/sysconfig/nftables.conf`, with the files their `include` lines name, directly or through other included files (a relative name is looked for in `/etc`, as `nft` does; a wildcard only in the file name; only regular files under `/etc`, with no link on the way; at most 64, and a file whose name has unusual characters (a space, a `#`) is not read; the samples the Red Hat family ships in `/etc/nftables` are not read until an `include` names them), `/etc/iptables/rules.v4` and `rules.v6` (Alpine: `rules-save` and `rules6-save`, where the counters `iptables-save -c` writes are ignored), `/etc/sysconfig/iptables` and
`ip6tables`, `/etc/firewalld/firewalld.conf`, `direct.xml`, `zones/*.xml` and `ipsets/*.xml`, and
`/etc/pve/firewall/*.fw`: never their contents, and it runs nothing (not `iptables`, not `nft`). A
default policy that refuses (`policy drop`, `:INPUT DROP`, `DEFAULT_INPUT_POLICY="DROP"`) counts as a
rule, so relaxing it to accept is "rules removed". A UDP socket in the outgoing port range (WireGuard's
51820) is listed once it stays for three rounds, marked as such, and never alerts. The first report of a
host is a baseline: nothing in it is "new".

**What is seen, and when.** Epiak reads the firewall's service state and its configuration files, never
the live ruleset. A change made only at run time (`nft flush ruleset`, `iptables -F`, `firewall-cmd`
without `--permanent`) is not seen until it is saved to the configuration. Whether a new port can be
reached is tested again when the configuration changes and once a day, not when the live rules change.

So that a moment does not become an alert: the agent sends a firewall that lost something (a service
stopped or removed, a file gone, fewer rules) only when the next round reads the same, so a file read
while its writer had emptied it, or `/etc/pve` away while its cluster service restarts, says nothing. A
loss ends as soon as the files and rule counts are back to what they were, not only a day later. A
port missing from a report stops alerting after 15 minutes, so a port you close recovers then, and a
service that rebinds within them changes nothing. It is kept for a day: if it comes back, it is the
same port (nothing is said, its first sighting stays) but the server connects to it again, and it
alerts again only if it answers and nobody disabled it; disable a port that comes and goes to silence
it. *Port closed* is recorded, dated when the port went, when the day is over. A Proxmox guest's `.fw` file
going with its guest is a change, not a loss. Past 64 files the report keeps the host's own files whole
and cuts the guests' ones, and a file of a cut directory is never counted as gone.

The **server** observes whether a new port can be reached: one TCP connection, from the server, to the
address Epiak already has for the host, once when the port is new, again when the host's firewall
changes, and once a day; never once you disable the port. It never connects to UDP ports (a connection
cannot prove them reachable), to ports only this machine can reach, or to any address the agent names.
The answer counts for the port's wildcard binds (`0.0.0.0`, `::`) and for that address only: a port
bound to another specific address of the host is listed as not checked.
Switch it off under Settings > Server (*Check from this server whether a new port can be reached*);
off, no port raises an alert as reachable. On a host's page, **Ports and firewall** lists the ports
(a port Docker publishes is marked: the host's firewall rules do not apply to it), and an operator
can **Disable** any of them, new or not, one only this machine reaches too: a disabled port never
raises the alert and the server never connects to it, until someone **Enables** it again. It is kept
by protocol and port and does not expire, so it stays disabled when the port closes and comes back,
or when a port only this machine reached opens to other machines.

| Threshold | Opens an incident when | For | Severity |
|---|---|---|---|
| New port reachable from other machines | a TCP port that opened in the last week answered the server's connection and nobody disabled it; closes when disabled, or 15 minutes after the port closed | none | medium |
| Firewall protection reduced | the firewall's service stopped or was removed (or ufw was switched off), or for a day after rules or a configuration file were lost, until they are back | none | medium |
| Firewall configuration changed | a firewall file changed in some other way; for an hour | none | info |

### A host's services

The agent also sends the list of the host's services, apart from the series (it adds none), every 60
seconds when it changed and after each connection: every loaded systemd unit of type `.service`, with
its state and whether a timer starts it, or on OpenRC the services started or failed. Nothing else of
a unit leaves the host: no description, no command line, no environment. A list has at most 512, the
failed ones first; the server keeps only what looks like a unit's name. An agent from before version
0.7.5 sends none.

On a host's page, **Services** lists them, with the views all, failed, scheduled and not monitored and
their counts, and a search. An operator switches a service's monitoring off in one gesture, and on
again: a service left out never raises *A service failed* or *A scheduled task failed* on that host,
and an incident open on it closes at the next evaluation ("Epiak no longer monitors the backup service
on the host nas1"); every other service of the host stays monitored. Switched on again, a service that
is still failed opens its incident after the threshold's time. The choice is kept by host and unit,
apart from the list: it stays while the unit is missing from a report and applies again when it is
back, follows a rename of the host and goes with the host. The incident of a failed service or
scheduled task offers **Stop monitoring this service** too, also for a host whose agent sends no list.
Each change is in the audit log (`service.unwatch`, `service.watch`).

### Health checks on a host's page

Under the host's header, **Health checks** lists, in words: how long ago it started and whether the
shutdown before was clean, kills for memory in the last 24 hours, kernel faults, the clock, the updates
pending (and how many are security), whether a reboot is required, the agent's version and connection,
the swap, the ports and the firewall. A line on top says "All passing" or "2 to look at"; what is not known is counted
beside it, never as passing. A fact that needs someone is in colour with its severity and a link to
its incident; the rest is gray. The list is made by the server from the same incidents and series as
everything else (`GET /api/v1/hosts/{name}/health`), so it cannot disagree with them. A host with no
agent shows only what its other sources give.

## Thresholds

Each threshold has a value, a time the condition must hold before an incident opens, and a
severity. The Linux package:

| Threshold | Opens an incident when | For | Severity |
|---|---|---|---|
| Filesystem used | a filesystem is more than 90% full | 5 min | medium |
| Inodes used | a filesystem has used more than 90% of its inodes | 10 min | medium |
| Memory available | less than 5% of the memory is available | 10 min | high |
| Swap used | more than 80% of the swap is used | 15 min | medium |
| CPU busy | the CPU is more than 95% busy | 15 min | medium |
| A service failed | a service of the host has failed (a systemd unit, or an OpenRC service) and has not come back: one that is starting again counts as failed until a run ends well | 1 min | high |
| A scheduled task failed | a service that a systemd timer starts ended its last run with an error. The timer runs it again by itself, so it is recorded with no message | 1 min | info |
| Filesystem error | a filesystem reports a device error, or `/` is read-only | 1 min | high |
| Temperature high | the hottest sensor of the machine is above 85 °C | 5 min | high |
| Temperature critical | the hottest sensor of the machine is above 95 °C | 1 min | critical |
| Out of memory | the kernel stopped a program for lack of memory in the last 30 minutes | none | medium |
| Out of memory, repeatedly | the kernel did so three times or more in the last 30 minutes | none | critical |
| Restarted without a clean shutdown | the machine restarted, and its agent was not stopped by the system first (a crash); for an hour. In a possible power cut it opens nothing: see [Incidents](incidents.md) | none | critical |
| Kernel fault flagged | the kernel flagged a machine check, a bad page, an oops, a warning or a soft lockup; until a boot without the fault | none | medium |
| Clock not synchronised | the kernel's clock has not been synchronised for 15 minutes | 15 min | medium |
| Reboot required for a week | a reboot has been required for more than 7 days | none | info |
| Security updates waiting for a week | security updates have been pending for more than 7 days | none | info |

Temperature comes from the machine's hardware sensors. A host without sensors (a virtual machine, a
container) has none and is never checked; a sensor that reads 0 or above 150 °C is a chip with no
real sensor behind it and is ignored. See [Temperature](#temperature).

Before you keep a new value, the threshold's form shows how many incidents the value would have
opened over the last 30 days, and how many the threshold really opened in that time. It is an
estimate from the stored series at 5-minute resolution, so a breach shorter than a few minutes can
count differently from the live check. Nothing is saved by the estimate.

Space thresholds skip network filesystems (NFS, SMB, 9p, Ceph, Gluster): the machine that serves
the volume watches it, so one full volume is one incident, not one per client.

The Proxmox VE package:

| Threshold | Opens an incident when | For | Severity |
|---|---|---|---|
| Node offline | the cluster sees a node offline, even if it still answers ping | 1 min | critical |
| Storage used | a storage pool is more than 85% full | 10 min | medium |
| Backup age | a guest's last backup is more than 48 hours old | 1 min | medium |
| Stopped though it starts at boot | a guest set to start at boot is stopped | 5 min | high |

A guest that no backup job covers is shown as a fact of its configuration, not as an incident.

A guest that ran and stops opens an incident, even if it does not start at boot: a shutdown by
mistake must be heard. If it was on purpose, acknowledge the incident or put the host in
maintenance. A guest that was already stopped when Epiak met it, has not run since and does not
start at boot (a template of sorts, a test machine) is in maintenance, and so is whatever depends
on it: no incident, and no time counted against its availability.

A machine that starts on demand runs, so it will stop "by mistake" every time. Set **On demand**
on its host page: while the guest is stopped nothing alerts and it shows in maintenance; while it
runs it is monitored as usual. To stop watching a guest altogether, **Disable host**: the reader
keeps it disabled, whereas a host you remove is created again at the next read.

### A threshold's value for one host

A host can have its own value, time, margin or severity for one threshold, or have it turned off.
The other hosts keep the threshold's values.

```sh
# the threshold's id
curl -H "Authorization: Bearer $TOKEN" https://epiak.example.com:8443/api/v1/thresholds
# db-01's own value: filesystems up to 97% are fine there
curl -X PUT https://epiak.example.com:8443/api/v1/thresholds/3/hosts/db-01 -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"value": 97, "enabled": true}'
# back to the threshold's values
curl -X DELETE https://epiak.example.com:8443/api/v1/thresholds/3/hosts/db-01 -H "Authorization: Bearer $TOKEN"
```

Fields left out keep the threshold's value; `"enabled": false` turns the threshold off for that
host only.

## Adding a Proxmox VE cluster

Epiak reads a cluster through its API with a token that can only read. On any node, as root:

```sh
pveum user add epiak@pve --comment 'Epiak, read only'
pveum acl modify / --users epiak@pve --roles PVEAuditor
pveum user token add epiak@pve monitor --privsep 0
```

The last command prints the token's secret once. `PVEAuditor` grants only `*.Audit` privileges;
Epiak tests the token when the cluster is added and refuses one that could change anything.

Then **Hosts › Add a Proxmox VE cluster**, with the address of any node (`https://192.0.2.10:8006`),
the token id (`epiak@pve!monitor`) and the secret:

1. **The certificate.** On first contact Epiak shows the fingerprint of the certificate the node
   presented. Compare it with the node's own (`pvenode cert info`, the `pveproxy-ssl.pem` or
   `pve-ssl.pem` line) and confirm. Epiak keeps it and refuses any other certificate afterwards. A
   certificate from your own authority can be given as a CA instead.
2. **The test.** Epiak reads the cluster once and says what it will do: the hosts it will add, the
   ones it will adopt, and the stopped guests that will stay in maintenance.
3. **Save.** The cluster is read every minute from then on.

From the API, `POST /api/v1/proxmox/test` with the same body answers `422 tls_unknown` with the
fingerprint in `params.fingerprint` on first contact; send it back as `tls_fingerprint`, then
`POST /api/v1/proxmox/clusters`:

```sh
curl -X POST https://epiak.example.com:8443/api/v1/proxmox/clusters -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{
    "name": "homelab", "url": "https://192.0.2.10:8006",
    "token_id": "epiak@pve!monitor", "secret": "…",
    "tls_fingerprint": "6C:1A:…"
  }'
```

`GET /api/v1/proxmox/clusters/homelab` shows the reader's state: the last read and how long it
took, the last error, and the nodes, guests, storage pools and series it read.

The address carries no user name or password (the token is the credential). A cluster saved with
them by an older version is shown without them, flagged `"url_has_credentials": true` with a warning
on its page; save the cluster to store the address clean. Epiak also logs a warning at startup
until then.

### What becomes a host

- Each node and each guest is a host. A host that already exists with the same name or address is
  adopted, not duplicated: it keeps its checks, labels and dependencies.
- A guest depends on its node. When it migrates, the dependency follows within a minute;
  dependencies you added yourself stay.
- A guest is pinged at the address its agent or configuration gives, while it runs. A guest with no
  address takes its state from the cluster: up while it runs, down when it stops after running or
  though it starts at boot, in maintenance when it has never run here.
- A guest that leaves the cluster takes the host Epiak created for it along; a host it adopted
  stays, unlinked.
- Every change is in the audit log, by `proxmox:homelab`.

When the cluster's API stops answering, the hosts whose state comes from the cluster are impacted
by one incident on the cluster, and one message goes out; their series stop rather than show the
last values.

### What is read

Every minute: the cluster's quorum and each node's, guest's and storage pool's usage. Every 15
minutes: each guest's configuration (whether it starts at boot, its address) and the backups on
each backup storage. The series have the names
[prometheus-pve-exporter](https://github.com/prometheus-pve/prometheus-pve-exporter) gives them
(`pve_up`, `pve_cpu_usage_ratio`, `pve_memory_usage_bytes`, …), with `cluster` and `host` labels, so
Grafana dashboards built for it keep working. Epiak adds `pve_guest_last_backup_timestamp_seconds`.

## Configuration files

The export carries a host's package when an administrator chose it, each threshold's per-host
values under `hosts`, and the clusters, with their token as a placeholder:

```yaml
proxmox_clusters:
  homelab:
    url: https://192.0.2.10:8006
    token_id: epiak@pve!monitor
    secret: proxmox/homelab/token
    tls_fingerprint: 6C:1A:…
```

Imported into the same server, the placeholder keeps the stored secret; into a new one, the import
asks for it. See [Configuration files](configuration-files.md).

## Your own rules, in PromQL

The packages' thresholds are for the usual cases. For anything else, write a rule: **Settings >
Thresholds**, at the bottom, **Advanced: rules in PromQL** (closed until you open it, and open when
a rule exists).

A rule has a name, an expression, a duration, a severity and labels. The expression returns the
series **in breach**, so the comparison is part of it: `node_load1 > 8`, `up == 0`,
`rate(http_errors_total[5m]) > 1`. **Check now** runs it and says how many series it returns at
this moment, with a few of them; saving checks it too and refuses one that does not parse or does
not run within the query limits.

- A series that stays in the answer for the duration opens an incident, on the host named by its
  `host` label (as for a package's threshold, held while that host is down). A series with no host
  opens an incident of its own, named by its instance.
- A series that leaves the answer closes its incident at once. If the query itself fails, open
  incidents stay as they are.
- A rule can be turned off, edited and deleted; turned off or deleted, its open incidents close.
  Rules are not tied to a package, so a host cannot give one its own values.
- Labels are notes kept with the rule; they are shown in the incident's name.

Rules are part of the configuration file (`rules:`, by name), and every change is in the audit log.
