---
status: accepted
date: 2026-11-15
decision-makers: maintainer
---

# Discover devices by unprivileged scans of registered ranges, listed for review before they become hosts

## Context and Problem Statement

Today every host in Epiak is added by hand, by an agent enrolling, or by a cluster reader. Pointing
Epiak at the networks and confirming what it found would be the largest onboarding gain left
(Principle V). The backlog holds a whole section on it (issues #122–#128, #130, #132), placed after
v1 by the maintainer on 2026-10-17 with four rules: scanning is opt-in and limited to ranges an
administrator registers, with a rate limit; the privileges are decided here; scans stay within the
budget of ADR-0011 and ADR-0013; MAC addresses are visible only on the scanner's own segment.

The section asks for an ADR on the scanning model and its privileges before any spec. It must settle:
what the server may hold to scan, what a scan probes and how fast, when it runs, what happens to what
it finds, how devices are identified, and where controllers and agents fit.

Today the ping check (`internal/probe/ping.go`) prefers unprivileged ICMP sockets
(`net.ipv4.ping_group_range`) and falls back to a raw socket only when the process holds
`CAP_NET_RAW`; the Docker image grants it as permitted. ADR-0017 makes every source of objects a
plugin, Proxmox VE and Coolify included.

## Decision Drivers

* No privilege beyond what the ping check already uses: discovery must work in a container or an
  LXC without new capabilities.
* Nothing scans until an administrator registers a range and asks for it (Principle VI); everything
  is audited.
* A /24 scan fits the small profile of ADR-0011 (1 vCPU, 512 MB) and does not trip an intrusion
  detection system with its rate.
* Nothing found becomes a host without a person's decision or a rule they wrote: the inventory must
  not fill with phones and TVs.
* Data whose source is uncertain says so, and a person can correct it.

## Considered Options

* **A. Unprivileged active scans (TCP connect, ICMP as ping does, the kernel's neighbor table)** (chosen).
* **B. Raw scans (ARP sweep, SYN scan) with `CAP_NET_RAW` required.**
* **C. A without privilege, plus raw ARP when the capability is there.**

## Decision Outcome

Chosen option: **A**, because it needs nothing the ping check does not already need, works in every
supported installation, and a single code path is simpler to test. What it misses (a device that
answers neither ICMP nor any probed port) is the price, accepted.

### Ranges and when they are scanned

- An administrator registers **ranges** in CIDR form (IPv4 first), each with a name, in
  Settings › Discovery. A range larger than **/16** is refused; the screen shows the estimated
  duration of one scan before saving.
- A range is scanned when an administrator clicks **Scan now**, and on a **schedule** that is **off
  by default**; switched on, its interval starts at **1 hour** and can be changed per range.
  Registering a range scans nothing by itself.
- A scheduled scan that would start while the previous one of that range still runs is skipped and
  logged. One scan runs at a time on the server; others wait in a queue.
- The administrator picks the **pace** of discovery among three, for the whole server:

  | Pace | Probes per second | Wait per TCP connection | A /24, short list | A /24, long list |
  |---|---|---|---|---|
  | Quiet | 20 | 2 s | about 6 min | about 21 min |
  | **Normal** (default) | 50 | 1 s | about 2 min | about 9 min |
  | Fast | 100 | 1 s | about 1 min | about 4–5 min |

  Normal is low enough not to alarm most intrusion detection; Quiet suits slow links or a strict
  IPS; Fast suits a homelab that wants results quickly.
- Registering, changing and removing a range, starting a scan and switching a schedule are audited.

### What a scan probes (no privilege)

- **ICMP echo** the way the ping check sends it: unprivileged socket, raw only if `CAP_NET_RAW` is
  already held.
- **TCP connect** to a port list; nothing else. No SYN scan, no UDP port scan, no raw ARP.
- **Port list**: a setting chooses **short** (the default) or **long**, plus **extra ports** the
  administrator adds, which apply to every range.
  - Short (about 25 ports, each suggesting a check or a package): 21, 22, 23, 25, 53, 80, 139, 443,
    445, 554, 631, 1883, 3306, 3389, 5432, 5900, 6443, 8006, 8080, 8123, 8443, 9090, 9100, 9182,
    9443.
  - Long: the 100 most common TCP service ports. The list is Epiak's own, written from IANA's
    assignments, not copied from nmap's `nmap-services` (its licence does not allow it).
- **MAC address** from the kernel's neighbor table (`/proc/net/arp`, IPv6 neighbors through
  netlink) after the probes have filled it. Only addresses on the server's own segment have one;
  other VLANs show address, names and ports.

### Identification (issue #124)

- **Names** from reverse DNS, mDNS and NetBIOS name queries (ordinary unicast or multicast UDP, no
  privilege).
- **Vendor** from the IEEE OUI registry, through a setting **off by default**: when on, Epiak
  downloads `oui.csv` from the IEEE and refreshes it monthly, as a file in the data directory. Epiak
  never ships the table, so its redistribution terms do not apply. Without it, devices show the MAC
  and no vendor.
- Wherever a vendor appears, the screen says it comes from the IEEE registry and may be wrong or
  missing.
- A **device type** and a coarse **operating system guess** come from open ports, vendor and the
  ICMP TTL. They are hints, labelled as such.
- An administrator can **edit the vendor, name and type** of any device. What a person wrote wins
  over the table and the guesses, and is kept across scans.

### What happens to what is found

- Devices land in a **Found** list, apart from the hosts: address, names, MAC, vendor, open ports,
  first and last seen, and the checks and package the ports suggest (issue #123: 22 suggests Linux,
  8006 Proxmox VE, 443 an HTTPS check with certificate expiry).
- **One click**, or several devices selected, turns them into hosts with a ping check and the
  suggested checks. The host remembers the device it came from.
- **Rules**, optional, written by an administrator: a match on range, open ports and vendor (for
  example "port 22 open in 10.100.0.0/24") creates the host with a chosen package and labels. Rules
  run after each scan; a host a rule created names the rule; rules are audited.
- A device can be marked **known** (expected, nothing to do) or **ignored** (never listed again).
  A device not seen for **90 days** leaves the list unless it is known or became a host.

### New devices (issue #125)

- A MAC address, or an address without a MAC, never seen before in a range appears on the
  **overview's timeline** as *New device*, and stays highlighted as **new** in the Found list until
  someone opens it or marks it. It is not an incident and sends no notification.
- The overview's timeline is built from incidents today; it gains this second kind of entry.

### Passive discovery (issue #128)

- On Linux, Epiak subscribes to the kernel's neighbor notifications (netlink `RTM_NEWNEIGH`), which
  needs no privilege and generates no traffic. A neighbor that appears inside a registered range is
  probed alone (ICMP and the port list) and enters the Found list; outside the registered ranges it
  is ignored.
- It only sees devices that talk to the server or cross its segment. Elsewhere there is no passive
  discovery.

### Agents and controllers

- **Agents (issue #126)**: decided here, built in a later spec. An agent scans **its own segment**
  with the same unprivileged techniques, when an administrator starts it or on the range's schedule,
  and sends results over the outbound connection it already has (ADR-0008). This is how MAC
  addresses and vendors reach VLANs with an agent. The first spec is the server only.
- **Controllers (issue #127)**: a network controller already knows every client's MAC, vendor, name,
  VLAN and switch port. Controllers are **official plugins** of ADR-0017, read-only, UniFi first.
  The plugin contract gains the kind `device`, with optional `vlan`, `switch` and `port`; devices
  from a plugin land in the same Found list.
- **SNMP** waits: WebAssembly cannot open UDP sockets, so it needs agent plugins or a host function
  added on purpose.

### Non-goals

- Raw scans of any kind: SYN, UDP port scans, raw ARP, packet capture.
- **Screenshots of web services (issue #132)**: a headless browser does not fit a single binary
  (Principle II); the issue is closed as not planned.
- **Security findings (issue #131)**: risky ports, ports that opened, duplicate addresses. They have
  their own ADR.
- Scanning IPv6 ranges by sweep (a /64 cannot be swept); IPv6 devices come from the neighbor table
  and from controllers.

### Consequences

* Good, because discovery works in a container, an LXC or a bare host with nothing beyond what ping
  already needs.
* Good, because nothing scans and nothing becomes a host without an administrator's choice, and
  every choice is audited.
* Good, because controllers reuse the plugin host instead of adding readers to the server.
* Bad, because a device that answers neither ICMP nor a probed port is not found; a controller plugin
  or an agent on its segment is the answer.
* Bad, because MAC addresses and vendors stop at the server's segment until agents scan.
* Bad, because the vendor needs an outbound download from the IEEE, off by default.
* Bad, because the long list with an hourly schedule keeps a /24 busy about 9 minutes an hour at the
  Normal pace; the screen shows the estimate so the administrator can choose the list and the pace.
* Follow-ups, in order:
  1. The discovery spec: ranges, scans (server), Found list, identification, rules, the timeline's
     new kind of entry, passive discovery; the network map (#130) can be specified on top of it.
  2. The `device` kind in `epiak.plugin/v1` and the UniFi plugin, after the plugins spec of ADR-0017.
  3. Scanning from the agent (#126).
  4. The security findings ADR (#131).

### Confirmation

- Tests:
  - a range larger than /16 is refused; registering a range starts no scan;
  - a scan never exceeds the rate of the chosen pace (measured against a fake network);
  - with neither `CAP_NET_RAW` nor `ping_group_range`, the scan still finds devices by TCP;
  - a scheduled scan that overlaps the previous one is skipped;
  - with the OUI setting off, Epiak makes no request to the IEEE;
  - a vendor edited by a person survives the next scan;
  - a new MAC produces one timeline entry and no incident;
  - a rule creates the host with its package, and the host names the rule;
  - a neighbor outside every registered range is ignored by passive discovery.
- The ADR-0011 benchmark with a /24 scan running on the small profile stays within the budget.

## Pros and Cons of the Options

### A. Unprivileged active scans

* Good, because no new capability, one code path, works everywhere ping works.
* Bad, because silent devices (no ICMP, no open probed port) are missed.

### B. Raw scans with `CAP_NET_RAW` required

* Good, because an ARP sweep finds every device on the segment, silent ones included, and SYN scans
  are faster.
* Bad, because discovery would not start without the capability, which many containers and LXCs do
  not grant, and a raw scanner in the monitoring server widens what it can do.

### C. Unprivileged, plus raw ARP when available

* Good, because silent devices are found where the capability exists.
* Bad, because two code paths, two sets of tests, and results that differ by installation.

## More Information

- Rules for the whole section, the maintainer, 2026-10-17 (issue #122). Inspired by reconYa, whose
  licence (CC BY-NC 4.0) is not compatible with Apache-2.0: ideas only, no code.
- The maintainer's decisions of 2026-11-15: no privilege beyond ping; a short or long port list
  (short by default) plus extra ports; Scan now plus a schedule off by default, 1 hour when switched
  on; server first, agent later; controllers as official plugins (UniFi), as Proxmox VE and Coolify
  become under ADR-0017; a Found list with optional rules; vendor downloaded from the IEEE when an
  administrator switches it on, with a notice that the source may be wrong and a way to correct it;
  passive discovery through the neighbor table; new devices on the timeline, not as incidents;
  screenshots out.
- Proposed while writing and accepted by the maintainer in review (2026-11-15): the /16
  limit with the estimate on screen, 90 days before an unseen device leaves the list, the short port
  list's members, names from mDNS and NetBIOS, the TTL-based guess, IPv6 only from the neighbor
  table and controllers. In the same review the maintainer turned the single rate into three paces
  (Quiet, Normal, Fast) for the administrator to choose.
