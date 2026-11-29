# Network discovery

Epiak can look for devices on the networks you register and list what answers, so adding a host is
one click instead of typing an address. It is **off until you register a range and ask for a scan**:
nothing is scanned on its own, and only the ranges you registered are ever scanned.

Discovery needs nothing beyond what the ping check already needs: no extra capability, no raw
sockets. A scan sends an ICMP echo the way the ping check does (an unprivileged socket, or a raw one
only if the process already holds `CAP_NET_RAW`) and opens plain TCP connections; a device that
answered is then asked for its names with two plain UDP questions (see *Who a device is*). Nothing
else. A device that answers neither the echo nor any port it tries is not found.

## Ranges

**Settings › Discovery › Add a range**: a name and the range in CIDR form (`192.168.1.0/24`). Only
IPv4 is scanned, and a range larger than a /16 is refused. Before saving, the form tells you how
many addresses there are and how long one scan takes at the current pace.

Registering a range scans nothing. To scan it, click **Scan now**. One scan runs at a time; the
others wait in a queue, and the screen shows the running scan and what waits.

Each range can also have a **schedule**, off by default. Switched on, the range is scanned again
after each interval, one hour at first and changeable from 10 minutes to 7 days. A scan that would
start while the previous one of the same range is still running or waiting is skipped and logged.

## Pace and ports

Both apply to every range.

| Pace | Probes a second | Wait for a connection | A /24, short list |
|---|---:|---:|---|
| Quiet | 20 | 2 s | about 6 min |
| **Normal** (default) | 50 | 1 s | about 2 min |
| Fast | 100 | 1 s | about 1 min |

A scan never goes faster than the pace, however many addresses it probes at once. Normal is low
enough not to alarm most intrusion detection systems; Quiet suits a slow link or a strict one.

The **short list** (the default) is about 25 ports, each of which suggests a check; the **long list**
is the 100 most common TCP ports (about 9 minutes for a /24 at Normal). **Extra ports** you add are
tried on every range.

## The Found list

**Found devices** (from Settings › Discovery) lists, for each device: its address, the names reverse
DNS gives it, its MAC address, the open ports, when it was first and last seen, and the checks and
package its ports suggest.

- The **MAC address** comes from the server's own neighbor table, so only devices on the server's
  own network segment have one. Other VLANs show address, names and ports.
- A device a host already monitors (the host has its address) is shown as such.
- A device not seen for **90 days** leaves the list, unless it is marked known, ignored, or became a
  host.

### Adding hosts

**Add as host** on a row, or tick several rows and use **Add as hosts**: each device becomes a host
named after the first label of its DNS name (or `ip-192-0-2-7`), with a ping check and the checks its
open ports suggest: a TCP check named for the service (`ssh` for 22, `smb` for 445, ...), and for
443 also a certificate-expiry check. Suggested checks are Medium severity. If one device fails, the
others are still added, and the screen says which failed.

The package a port suggests (22 or 9100 Linux, 3389 or 9182 Windows, 8006 Proxmox VE through a
cluster) is shown, not applied: a Linux package on a host with neither agent nor exporter would show
empty charts. Choose it on the host's page once it has an agent.

### Known and ignored

- **Known**: expected, nothing to do. It stays in the list.
- **Ignore**: hides the device and never lists it again. **Show › Ignored** brings them back, and
  **List again** undoes it.

## The network map

**Network map** (button on this screen, and **Map** beside List and Tree on the Hosts screen; the
address is `/network-map`) draws what Epiak knows of the network: the monitored hosts and the found
devices that are not hosts yet, one panel per IPv4 subnet. A subnet is the registered range that
holds the address (the most specific, when several do), or the /24 around it; a host whose address
is a name or an IPv6 address is in **Other**. A host and a device with the same address are one node.

- **Shape is the type.** A diamond is something that connects (router, switch, access point), a
  square a machine (Proxmox node, Coolify server, server, NAS, workstation), a circle a guest or an
  application (a VM, a container, a Coolify resource, anything that runs on another host), a
  triangle an end device (printer, camera, phone, TV, IoT) and a hexagon a device whose type is not
  known. The type is also written in the node's tooltip and for screen readers.
- **Color is only an open incident.** A host with an open incident takes that severity's color,
  and the state is written under its name; an impacted host is medium. Everything else, a healthy
  host included, is neutral. A found device nobody monitors is a **dashed outline**: it is not a
  problem.
- **Tree** (the default) puts the subnet at the root, its gateway (the router with the lowest
  address, when there is one) under it, and the devices under that, a guest below the machine it
  runs on. Many devices under one parent form a grid instead of one tall column. **Radial** puts the
  subnet at the center and each level on a ring. The choice is kept on this browser.
- **Zoom** with the buttons, and scroll the drawing inside its panel. The search keeps the nodes
  that match, and the ones above them.
- **Click** a host to open its page; click a device to open the Found list at its address.

Only administrators read discovery, so anyone else sees the hosts alone. A device's shape follows the
type shown in the Found list (guessed, or written by a person; see *Who a device is*).
## Who a device is

A device in the list also shows a **type**, a **vendor**, a **name** and a coarse **system**. None of
them is a fact; the screen says where each comes from.

- **Names** come from reverse DNS and, for a device that answered, from mDNS (a unicast question to
  its port 5353) and NetBIOS (UDP 137). They are plain UDP, need no privilege, wait a second at most
  and take a slot of the scan's pace, like any probe, so they count against the rate.
- **Vendor** comes from the IEEE's registry of MAC address prefixes, through a switch that is **off by
  default**: *Settings › Discovery › Vendors and passive discovery*. Switched on, Epiak downloads
  `oui.csv` from `standards-oui.ieee.org` into its data directory and refreshes it every month. It is
  never shipped with Epiak. With it off, Epiak makes no request to the IEEE and devices show no
  vendor. If a download fails, the reason and the time show on that screen, Epiak tries again later
  and keeps the table it has. The registry **may be wrong or missing** (a randomized address has no
  vendor), and wherever a vendor shows the screen says so.
- **Type** (`router`, `switch`, `access-point`, `printer`, `camera`, `nas`, `server`, `workstation`,
  `phone`, `tv`, `iot`, `unknown`) and **system** (Windows, Linux or Unix-like, macOS, firmware) are
  guessed from the open ports, the vendor and the name, and are marked as guesses. The unprivileged
  echo Epiak sends does not return the TTL, so the guess does not use it.

### Correcting a device

**Details** on a row opens what Epiak knows and lets you write the name, the vendor and the type
yourself. What you write **wins** over the registry and the guesses and **is kept** when the device
is scanned again; the row says *edited*. Leave a field empty to give it back to them. Edits are in
the audit log (which fields, not what you wrote), and a name you wrote is the one a host made from
the device takes.

## New devices

A MAC address, or an address without a MAC, that was never seen before in a range is a **new
device**. It appears once on the overview's **last 24 hours** timeline as *new device* (a hollow
diamond: information only; it is not an incident and nobody is notified) and stays highlighted as
**New device** in the Found list until you open it (**Details**), mark it known or ignored, edit it
or add it as a host. The same MAC at another address (a device that got a new lease) is not new; a
MAC never seen at an address already known is.

## Rules

*Settings › Discovery › Rules* (optional). A rule matches on a **range**, **open ports** (all of them)
and a **vendor** word, and its action is to create the host: with the **package** and **labels** you
choose, the way *Add as host* does it. At least one thing must be matched.

Rules run after each scan and after a passive probe, for devices that nothing monitors and that you
did not mark known or ignored. The first rule by name that matches wins, and a device gets a host
from a rule **once**: not again after a later scan, nor if you remove the host. The host carries the
label `discovered_by` with the rule's name, and the Found list names the rule. Removing a rule keeps
its hosts; removing a range removes the rules that match only it. Rules are audited, and are in the
configuration file.

## Passive discovery

*Settings › Discovery › Vendors and passive discovery*, off by default, Linux only. Epiak listens to
the neighbor notifications of the server's own network stack (`RTM_NEWNEIGH`): it needs no privilege
and sends nothing. A neighbor inside a registered range is **probed alone** (echo and the port list,
at the pace) and enters the Found list, even if it answers no probe, since the kernel resolved its
MAC; a neighbor outside every range is **ignored**. It only sees devices that talk to this server or
cross its segment, and the same neighbor is not probed again for ten minutes.

**IPv6**: addresses in the kernel's IPv6 neighbor table are attached to the device with the same MAC
and shown on its details. A range is never swept in IPv6, and an IPv6 neighbor with no device of that
MAC is not listed.

## Scanning from an agent

The server only sees the MAC addresses of its own network segment. A range on another VLAN can be
scanned **by an agent that sits on it**: in **Settings › Discovery**, a range's form has **Scan
from**, with *The server* (the default) or an agent. An agent is offered only if its host has an
address **inside the range**; an agent that has one but is too old to know the job is listed under
the field with the reason, and is offered once it is updated.

A range an agent scans is **never scanned by the server**, by Scan now, by its schedule or by an
import. The agent runs the same probes the server does (the echo, the TCP connects, the MAC from its
own neighbor table, and the names) at the same pace and with the same port list, which are the
server's settings, sent along with the job. It opens no port: the request arrives, and the devices go
back, over the connection it already has. The agent also refuses a range none of its own addresses
is in, so a server cannot point agents at a network of its choice.

What it finds enters the same Found list, and the device's details say **which agent scanned it
last**. The vendor, the rules and the *New device* entries work as for any scan, on the server.

Scans are queued **per agent**: one at a time on each agent, beside the server's own scan. If the
agent is **offline** when a scan is asked for or falls due, the scan is **skipped and shown** on the
range ("last scan skipped: the agent on edge was offline"), never kept waiting; the next interval of
the schedule, or the next click, tries again. A scan that was running when the agent went away ends
as failed, with the reason.

Removing the host of a range's agent leaves the range assigned to no one, and the screen says so: it
does not go back to the server by itself.

## Everything is audited and exported

Registering, changing and removing a range, starting a scan, switching a schedule, changing the
pace and the two switches, choosing who scans a range, marking and editing a device, writing and removing a rule, and adding
hosts (by hand or by a rule) are in the audit log. The settings, the ranges and the rules are in the
[configuration file](configuration-files.md) (`discovery:`, with `vendor_registry`, `passive` and
`rules`; a range an agent scans has `agent: <host>`); what the scans found is data, not configuration,
and is not.

## What comes later

Scanning through network controllers. See
[ADR-0018](../decisions/0018-discover-devices-by-unprivileged-scans-of-registered-ranges.md).
