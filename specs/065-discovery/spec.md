# Feature Specification: Network Discovery, Part 1 (Ranges, Scans, the Found List)

**Feature Branch**: `discovery-1`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issues #122 (discovery of devices) and #123 (suggested checks and package).

**Decisions this spec builds on**: [ADR-0018](../../docs/decisions/0018-discover-devices-by-unprivileged-scans-of-registered-ranges.md)
(accepted: the scanning model, privileges, paces, probes, the Found list), ADR-0011 and ADR-0013
(budget), spec 005 (packages), spec 006 (everything editable in the UI), spec 030 (settings frame).
No new ADR: nothing here changes a decision.

## What this part builds

An administrator registers ranges, scans them (now, or on a schedule that is off by default), reads
what answered in a **Found** list, and turns devices into hosts. Everything else of the ADR is
**later parts** (listed at the end).

## User Scenarios & Testing

### User Story 1 - Register a range and scan it (P1)

1. **Given** Settings › Discovery, **When** an administrator adds a range (name, CIDR), **Then** it
   is stored and **nothing is scanned**. A range larger than /16, a CIDR that is not IPv4 or a name
   already used is refused; the form shows how many addresses and about how long one scan takes at
   the chosen pace and port list before saving.
2. **When** they click **Scan now**, **Then** the range joins the queue; one scan runs at a time on
   the server. Settings › Discovery shows the running scan, its progress and the queue.
3. **When** they switch a range's schedule on, **Then** it starts at 1 hour (changeable per range,
   10 minutes to 7 days). A scheduled scan that would start while the previous scan of the range is
   still running or queued is skipped and logged.
4. The administrator picks the **pace** of the whole server (Quiet 20 probes/s and 2 s wait, Normal
   50/s and 1 s, Fast 100/s and 1 s), the **port list** (short or long) and **extra ports** that
   apply to every range.
5. Registering, changing and removing a range, starting a scan, switching a schedule and changing
   the discovery settings are audited.

### User Story 2 - Read what was found (P1)

A scan probes each address with an ICMP echo (as the ping check sends it) and a TCP connect to each
port of the list, nothing else. A device is an address that answered the echo or accepted a
connection. For each device the **Found** screen lists the address, the names (reverse DNS), the
MAC address (from the kernel's neighbor table, only for the server's own segment), the open ports,
first and last seen, the checks and package the ports suggest, and whether it is already monitored
(a host has its address, or it was turned into one).

- Devices not seen for **90 days** leave the list, unless known or turned into a host.
- A device is marked **known** (expected) or **ignored** (hidden, never listed again, kept so it
  does not return); either mark can be undone.

### User Story 3 - Turn devices into hosts (P1)

**Given** a device, **When** the administrator clicks **Add as host**, or selects several and
clicks the bulk action, **Then** each becomes a host (name from its first reverse-DNS label, else
`ip-a-b-c-d`; a taken name gets `-2`, `-3`) with a ping check and the checks its open ports
suggest. The host remembers the device it came from; the device shows the host. A failure of one
does not stop the others; the answer says which succeeded.

### User Story 4 - Suggested checks and package (#123)

Open ports suggest checks: every port in the short list suggests a TCP check named by its service
(22 `ssh`, 445 `smb`, 3306 `mysql`, ...); 443 also suggests a certificate-expiry (TLS) check;
22 and 9100 suggest the Linux package, 9182 and 3389 the Windows package, 8006 the Proxmox VE
package (through a cluster reader, so only shown).

### Edge cases

- With neither `CAP_NET_RAW` nor `ping_group_range`, ICMP fails and the scan still finds devices by TCP.
- Overlapping ranges: one device per address; the latest scan's range owns it.
- A removed range removes its devices unless they are known or hosts.
- A device that changes its MAC keeps its row and takes the new one.
- Shutting down mid-scan loses the running scan; the schedule starts a new one.

## Requirements

- **FR-001** Ranges: CIDR IPv4, up to /16 (more is refused), name, schedule off by default.
- **FR-002** Registering a range scans nothing. Scans start only by Scan now or an enabled schedule.
- **FR-003** One scan at a time; the others queue (FIFO, one entry per range). A scheduled scan of
  a range still running or queued is skipped and logged.
- **FR-004** The rate of probes never exceeds the pace's, whatever the number of workers.
- **FR-005** Probes: ICMP echo as `internal/probe` sends it, TCP connect to short or long list plus
  extra ports. No raw sockets, SYN, UDP or ARP.
- **FR-006** MAC from `/proc/net/arp` after the probes; IPv4 only in this part.
- **FR-007** Names from reverse DNS.
- **FR-008** The Found list as in User Story 2; ignored devices are kept, never listed unless asked.
- **FR-009** One click or a selection makes hosts (User Story 3), through the inventory's own
  creation; suggested checks are Medium severity.
- **FR-010** 90-day expiry of unseen devices that are not known, ignored or hosts.
- **FR-011** Audit: `discovery.range_create`, `range_update`, `range_delete`, `scan` (by a person, or
  by the schedule, with the trigger in the detail), `schedule` (switched on or off), `settings`,
  `device_mark` and `devices_adopt` (with a `host.create` entry per host). A skipped scheduled scan is
  logged, not audited.
- **FR-012** Configuration round trip: ranges and settings are in the export file (`discovery:`);
  found devices are data, not configuration, and are not.
- **FR-013** Settings › Discovery (ranges, schedule, pace, ports) and the Found screen, in en and
  pt-BR, following DESIGN.md. Guide in both languages.
- **FR-014** Tests use a fake network and a fake clock; nothing is scanned (only `127.0.0.0/8` or
  RFC 5737 ranges, with a fake network).

## Success criteria

- A /24 scan at Normal with the short list takes about 2 minutes (254 addresses x 26 probes / 50 per second).
- The Found list shows a device within one page load of the scan's end.

## Assumptions (made for the maintainer, who could not be asked)

- **Probes per address** are one echo plus one connect per port, paced one probe per slot; the
  estimate on screen is `addresses x (1 + ports) / rate`, which reproduces ADR-0018's table.
- **Workers** are `rate x wait + 8`, enough to keep the pace with filtered ports; the pace, not the
  worker count, is the limit.
- Reverse-DNS lookups are not paced: they are answered by the resolver, one per device found.
- The package suggestion is **shown, not applied** when making a host: a host with the Linux
  package and neither agent nor exporter would show empty charts; the administrator chooses it
  later (spec 005). The Proxmox suggestion points at a cluster reader.
- **Ignored devices never expire**, so they cannot come back after 90 days.
- The host created from a device has no labels. The ping check is the host check (as `POST /hosts`).
- The schedule interval bounds (10 minutes to 7 days) are mine; ADR-0018 says only 1 hour by default.
- The scan queue and progress are in memory; a restart forgets them (the last result per range is stored).
- The Found screen lives at `/discovery`, opened from Settings › Discovery (no new side-rail place).
- Epiak's long port list is written for this project from common service assignments (no copying
  of third-party lists).

## Later parts (not in this spec)

IEEE OUI vendor (setting, monthly download); mDNS and NetBIOS names; device type and OS guess from
TTL; editing vendor, name and type; rules that create hosts; *New device* entries on the overview's
timeline; passive netlink discovery; IPv6 from the neighbor table; scanning from agents (#126);
controllers as plugins (#127).
