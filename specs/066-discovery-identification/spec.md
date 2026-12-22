# Feature Specification: Network Discovery, Part 2 (Identification, Rules, New Devices, Passive Discovery)

**Feature Branch**: `discovery-2`

**Created**: 2026-11-16

**Status**: Draft

**Input**: Issues #124 (identification of devices), #125 (new device on the timeline) and #128
(passive discovery).

**Decisions this spec builds on**: [ADR-0018](../../docs/decisions/0018-discover-devices-by-unprivileged-scans-of-registered-ranges.md)
(accepted: identification, rules, new devices, passive discovery), spec 065 (part 1: ranges, scans,
the Found list), spec 005 (packages), spec 006 (everything editable in the UI), spec 030 (settings
frame). No new ADR: nothing here changes a decision.

## What this part builds

The "later parts" of spec 065 that ADR-0018 assigns to the discovery spec, except scanning from
agents (#126) and controllers (#127), which stay for their own specs:

1. **Vendor** from the IEEE OUI registry, through a setting that is off by default.
2. **Names** from mDNS and NetBIOS besides reverse DNS.
3. **Device type** and a coarse **OS guess**, as hints.
4. **Edits** of vendor, name and type by an administrator, which win and survive scans.
5. **Rules** that create hosts after a scan.
6. **New device** entries on the overview's timeline, and the *new* highlight in the Found list.
7. **Passive discovery** from the kernel's neighbor notifications (Linux), off by default.
8. **IPv6 neighbors** attached to the IPv4 device with the same MAC.

## User Scenarios & Testing

### User Story 1 - See who made a device (P1)

1. **Given** the setting *Vendor from the IEEE registry* is off (the default), **Then** Epiak makes
   **no request to the IEEE** and devices show the MAC and no vendor.
2. **When** an administrator switches it on, **Then** Epiak downloads `oui.csv` from
   `https://standards-oui.ieee.org/oui/oui.csv` into the data directory and refreshes it monthly.
   The table is never shipped in the repository or the binary.
3. A failed download or refresh is logged and shown on Settings › Discovery (when and why); it never
   stops anything, and the table already downloaded keeps serving.
4. Wherever a vendor shows, the screen says it comes from the IEEE registry and may be wrong or
   missing. A randomized (locally administered) MAC has no vendor.

### User Story 2 - Names, type and OS (P1)

A scan asks each device it found for its names also by **mDNS** (a unicast query to port 5353, PTR
for the reverse name) and **NetBIOS** node status (UDP 137), besides reverse DNS: plain UDP, no
privilege, short waits, and **paced with the scan's probes**, so they count against the rate. From
open ports, vendor and names Epiak guesses a **type** (`router`, `switch`, `access-point`,
`printer`, `camera`, `nas`, `server`, `workstation`, `phone`, `tv`, `iot`, `unknown`) and a coarse
**OS** (`windows`, `linux`, `macos`, `embedded`, or none). Both are labelled as hints on screen.

### User Story 3 - Correct what is wrong (P1)

**When** an administrator edits a device's vendor, name or type, **Then** it is stored apart from
what scans found, the device marks it as edited, it **survives the next scans**, and it is audited
(`discovery.device_edit`). Clearing an edit gives the field back to the table and the guess.

### User Story 4 - Rules (P2)

An administrator writes rules in Settings › Discovery: a **match** on range, open ports (all of
them) and vendor (a word it contains), and an **action**: create the host with a chosen package and
labels, through the same path as *Add as host*. Rules run after each scan (and after a passive
probe), on devices not yet monitored, not known and not ignored. The host carries the label
`discovered_by=<rule>` and the device remembers the rule; the Found list shows it. Rules are
audited, and are in the configuration file (`discovery:`).

### User Story 5 - New devices (#125)

A MAC address, or an address without a MAC, never seen before in a registered range becomes one
**New device** entry on the overview's timeline (not an incident, no notification) and stays
highlighted as **new** in the Found list until someone opens it, marks it, edits it or adds it as a
host.

### User Story 6 - Passive discovery (#128)

**When** the administrator switches on *Passive discovery* (Linux only, off by default), Epiak
subscribes to neighbor notifications (`RTM_NEWNEIGH`, no privilege, no traffic of its own). A
neighbor inside a registered range is probed alone (echo and port list, paced) and enters the Found
list; one outside every range is ignored. IPv6 neighbors are attached to the device with the same
MAC.

## Requirements

- **FR-001** With *oui_enabled* off, no request is made to the IEEE. On, the file is downloaded when
  absent or older than 30 days, validated before replacing the old one, and read into memory.
  Failure is logged and kept in the settings status; a failed attempt is retried after 6 hours.
- **FR-002** mDNS and NetBIOS lookups happen only for an address that answered, take one slot of the
  pace each, and wait at most the pace's wait. No privilege: ordinary UDP sockets.
- **FR-003** Type and OS come from open ports, the effective vendor and the names, in code
  (`GuessType`); they are computed when read, so a new vendor table improves old devices.
- **FR-004** Device JSON gains `name`, `vendor`, `vendor_source` (`ieee`, `edited`, or empty),
  `type`, `os`, `edited` (the list of fields a person wrote: `vendor`, `name`, `type`), `new`,
  `new_at`, `rule`, `ipv6`. Edits never change in a scan.
- **FR-005** `PATCH /discovery/devices/{id}` takes `state`, `seen`, `vendor`, `name`, `type`
  (an empty text clears an edit); an edit is audited with the field names, not the values.
- **FR-006** Rules: CRUD under `/discovery/rules`, name unique, at least one criterion, a package
  that exists, labels valid; audited (`discovery.rule_create`, `rule_update`, `rule_delete`); a host a
  rule makes is audited as `host.create` plus `discovery.rule_apply`.
- **FR-007** A device is new when no row has its address and none has its MAC. `GET
  /discovery/new-devices?since=` lists them for the timeline; the entry is one per device, forever
  recorded in the row (`new_at`), and no incident or notification is created.
- **FR-008** Passive discovery is a setting, off by default; the listener starts and stops with it.
  A neighbor in no registered range is ignored. Probes of passive discovery go through the same
  pacer settings and never run while a scan runs.
- **FR-009** Configuration round trip: the two switches and the rules are in `discovery:`.
- **FR-010** Settings › Discovery and the Found screen in en and pt-BR, following DESIGN.md; guide
  in both languages. Part 1 behaviour is unchanged where this list does not require it.
- **FR-011** Tests use a fake network, a fake HTTP transport and a fake clock; only RFC 5737 and
  `127.0.0.0/8` addresses.

## Success criteria

- With the switch off, a counting transport sees zero requests over a scan and a tick.
- A vendor edited by a person is unchanged after the next scan.
- Discovering the same new MAC twice leaves one timeline entry and zero incidents.

## Assumptions (made for the maintainer, who could not be asked)

- **No TTL.** `internal/probe` returns only up/latency; an unprivileged ping socket does not expose
  the reply TTL there. The OS guess uses ports, vendor and names only (no TTL), as ADR-0018 allows
  when TTL is not available without privilege.
- **Type and OS are not stored**, they are computed on read from ports, effective vendor and names.
- **Edit semantics**: sending a non-empty text sets the edit, an empty text clears it. The audit
  carries which fields, not the text.
- **Name sources** are merged in order reverse DNS, mDNS, NetBIOS into `names`; the first one is the
  device's name unless edited (`name`). The host made from a device takes the edited name first.
- **Rules**: the vendor criterion is a case-insensitive substring of the effective vendor, the
  ports must all be open, the range is optional. A rule with no criterion is refused (it would match
  everything). The first matching rule by name order wins. A rule acts only on a device nothing
  monitors that is neither known nor ignored, and a rule's host is made once (the device keeps the
  host link). Rules also run after a passive probe.
- **The package of a rule** is one of the host packages (spec 005, `linux`, `windows`...), chosen
  as an administrator's choice. Unlike *Add as host*, which only suggests, a rule applies it because
  the administrator wrote it.
- **Rule label**: `discovered_by=<rule name>` is added to the host's labels, since a host has no
  field for its origin and labels are shown everywhere hosts are.
- **A MAC that moves to a new address** is the same device that already was seen: no new entry. An
  address without a MAC that returns after expiring is new again. A MAC never seen before that
  appears at an address already listed is new (the row is the same, its *new* time is renewed). This
  is intended, and includes an address whose MAC was unknown and is read later: the address may now
  belong to another machine, and a device the administrator takes for new is cheaper than one taken
  for a known device that is not.
- **Removing a range removes the rules that match only it** (the rules table cascades): a rule with
  no range left would otherwise match every range. The confirmation says so.
- **A device is made a host once**: `adopted` remembers it, so a rule does not recreate a host the
  administrator removed.
- **IPv6**: neighbors are read from the kernel's table (Linux) after a scan and on notifications and
  attached to the device with the same MAC. Unmatched ones are skipped: ranges are IPv4 only
  (ADR-0018), so no registered range can be tied to them.
- **OUI download**: User-Agent `Epiak-discovery`, a 32 MB limit, a 30-day interval, a 6-hour retry
  after failure, and a header check of the CSV (`Assignment`, `Organization Name`) before it replaces
  the file. Switching the setting off unloads the table from memory and keeps the file.
- **Passive probes** are debounced per address (10 minutes) and queue behind scans.
- **New highlight**: "opens" is the *Details* panel of a device in the Found list, which marks it
  seen; so does any mark, edit or *Add as host*.
- **Timeline**: the new-device entries are fetched only for administrators (discovery is
  administrator-only) and merged by time with the incidents' lines.
- The estimate on screen is unchanged; names add a few probes only for devices found.

## Later parts (not in this spec)

Scanning from agents (#126); controllers as plugins (#127); security findings (#131).
