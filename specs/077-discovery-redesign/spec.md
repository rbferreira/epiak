# Feature Specification: Discovery list redesign

**Feature Branch**: `discovery-redesign`

**Created**: 2026-11-27

**Status**: Implemented

**Input**: Issue #284. The maintainer, on the production screen: "E que bosta essa tela de discovery
em?", and "Faz o redesenho, capricha!". The review of that screen with production data (68
devices, 30 of them already hosts) is in the issue's comment.

**Decisions this spec builds on**: spec 065 (discovery, ADR-0018), spec 066 (identification, the
*new* highlight, edits), spec 070 (agent scanning), DESIGN.md (§2 color only on what is open, §4
Table and Pages "a list of things", §5 no maximum width on screens that show data, §8 density
tokens). No new ADR: no structural decision, the store and the API keep their shape and only grow
fields.

## What is wrong today

1. The list answers no question. Its default shows everything, so the 30 devices that are already
   monitored bury the 38 that are not.
2. *New* is on nearly every row, hosts included, because it only clears when someone opens or marks
   a device.
3. A row is ~260 px tall: nine columns in a narrow page, two full timestamps with seconds, three or
   four stacked buttons, "(palpite)" in every cell and the IEEE caveat on every vendor.
4. Guesses go wrong where the facts were at hand. A device's host name ("ap-lobby", "uap-pro") is
   ignored. The Linux package is suggested for anything with port 22, Macs and Windows included.
5. One device that changed address is listed twice (the same MAC at two addresses, one gone before
   the other came).
6. A device answering on telnet or ftp looks like every other row.

## User stories

### US1: "What is on my network that I do not watch?" (P1)

The screen opens on the devices that need a decision: not a host, not marked known, not ignored.
A row of counters on top shows the views and their counts: **To review**, **Exposed**,
**Monitored**, **Known**, **Ignored**, **All**. A counter is a filter: clicking it shows that view.
The view is kept in the address (`?view=`), so a link and the browser's back button keep it.

**Acceptance**
1. With production's data the default view lists the 38 devices that are not hosts, and no host.
2. Each counter shows the number of devices of its view. Zero is muted.
3. **Exposed** counts the devices with an exposed service (US4) that are not ignored.
4. A device a host monitors is counted under Monitored only, and offers no Known or Ignore.

### US2: A row that reads at a glance (P1)

A device is one row of about 52 px: two lines.

| Column | First line | Second line (mono, muted) |
|---|---|---|
| Device | The name (the edit, else the host's name, else the first DNS name without the zone most names share), or "No name" muted; the badges *New* and *Exposed* | address · MAC · vendor (short) |
| Kind | The type word | The OS, when guessed |
| Ports | The open ports in mono, at most five, then "+N" | — |
| Seen | "now" or a relative time ("3 h ago") | "since 20/11" |
| | The action: **Monitor** (primary in the row, outlined) for a device that is not a host; **Open host** (a link) for one that is | |

- Rows group by kind under a heading row with the kind and the count (Servers 4, Workstations 3,
  Phones 4, IoT 14…), the groups in a fixed order. Inside a group, exposed first, then new, then by
  address.
- A **⋯** button opens a menu: Details, Mark as known / Back to review, Ignore / Restore.
- Clicking the name or Details opens the details below the row, across the full width.
- **Absent**: a device not seen for more than a day is muted and its "Seen" says how long.
- The zone shared by most names (e.g. `lab.example`) is not repeated; the full name is in the
  tooltip and in the details.
- Vendors are shortened for the row ("Tuya Smart Inc." → "Tuya Smart", "Apple, Inc." → "Apple");
  the full name is in the tooltip.
- No "(guess)" in the row. The details say once that type, OS and vendor are guesses, and from
  what.
- On a phone (< 760 px) each row is a block: name and badges, the meta line, then kind, ports and
  seen in one muted line, and the action.

### US3: Details that explain (P2)

The details of a device, below its row, in two columns (one on a phone):
- **What Epiak knows**: every name, the open ports with their service names, first and last seen
  (absolute), the addresses it had before, other addresses with the same MAC now, who scanned it,
  the rule that made its host, IPv6. The guesses with their source ("type guessed from the open
  ports and the vendor"; "vendor from the IEEE registry, may be wrong or missing").
- **If you monitor it**: the checks and the package that would be created, or the host that
  monitors it.
- **Correct it**: the existing form (name, vendor, type).

### US4: Exposed services stand out (P2)

A device answering on a clear-text remote-access service is marked **Exposed** with the services:
telnet (23, 2323), ftp (21), rsh/rlogin/rexec (512–514), tftp is UDP and not scanned. SMB (445,
139) counts as exposed on a device whose kind is not a workstation or a NAS. The badge is the word
and the services in `--med`, the one color in the list besides *New*'s rule: it is a problem open
now (DESIGN.md §2). Exposed rows come first in their group.

### US5: Right facts, fewer wrong guesses (P1)

1. A device's **new** flag is off once a host monitors it: the server reports `new: false` for a
   device with a host, whatever the stored flag says.
2. The host's name counts as one of the device's names for the type guess (so "ap-lobby" is an
   access point and "sw-us8" a switch).
3. Ubiquiti's product prefixes are words of the guess: `uap`, `u6`, `u7` → access point; `usw` →
   switch; `udm`, `ucg`, `uxg`, `usg` → router.
4. A device answering DNS (53) at the first address of its range, with nothing open but
   management ports, is the range's router. A DNS server elsewhere (a Pi-hole) stays a server.
5. A network kind (router, switch, access point, printer, camera, TV, IoT) has firmware, even from
   Apple: its OS guess is checked before the vendor's.
6. Packages are suggested by the guess, not by a port alone: Linux for a device whose OS guess is
   Linux (or unknown with port 22 or 9100 and a server kind); Windows for a Windows guess; Proxmox
   for 8006. Never Linux for a macOS, Windows or firmware guess.
7. **One device, one row.** Two rows with the same MAC where the older was last seen before the
   newer was first seen are the same device that changed address: the list shows the newer, with
   the older address under "Before at" (the first row that appeared after the older one ended takes
   it). Rows whose times overlap stay apart, each saying which other address has its MAC. A row a
   host was made from is never folded. A decision (known, ignored, opened) on a device is written to
   its folded rows too, so the old address coming back does not bring it back undecided. The search
   finds a device by an old address.

**Acceptance**: the production examples of the issue: 10.100.0.1 router; ap-lobby, ap-office,
ap-bedroom, ac-pro, uap-pro access points; sw-us8 switch; no Linux package for MBP-de-Alex,
Mac-Alex, Note-Alex, the switches and APs; Watch once; 10.100.0.5 exposed (ftp, telnet, smb) and
"same MAC as 10.100.0.1".

## Out of scope

- Merging the stored rows (a migration): the fold is a read. Expiry already removes the older row
  after 90 days.
- New scan behaviour, ports or ranges.
- The network map, beyond receiving the better types.

## Requirements

- **FR-001** `GET /discovery/devices` keeps its shape and adds, per device: `exposed` (service
  names, may be empty), `previous` (`[{address, last_seen}]`), `same_mac` (addresses), and `new` is
  false for a device with a host.
- **FR-002** The fold (US5.7) happens in `ListDevices`, before the filter on state: a folded row's
  state and edits are the newer row's. The overview's timeline of new devices reads the rows
  unfolded, so a device that was new keeps its entry.
- **FR-003** The screen fetches `show=all` once and filters the views in the browser (the list is
  small: hundreds at most).
- **FR-004** Every color is a token. Severity color only for *Exposed* (`--med`). *New* keeps its
  `--strong` rule and word.
- **FR-005** Density by the tokens (`--row-h`, `--control-h`): a desk row of two lines, 44 px
  targets on a coarse pointer.
- **FR-006** pt-BR and en strings for everything new; the parity test passes.
- **FR-007** The page uses the width it is given (no `max-width` of a form) — it shows data.

## Success criteria

- **SC-001** With production's data at 1440 × 900 the first screen shows the counters and at least
  ten devices (today: two).
- **SC-002** No row taller than 64 px on a desk, details closed.
- **SC-003** No device that is a host carries *New*.
- **SC-004** The US5 acceptance list holds against production's data (checked through the API after
  the release).

## Tasks

- [x] T001 Go: `new` off for hosts; host name in the guess; Ubiquiti words; router rule; OS order;
  package by guess (`guess.go`, `ports.go`, `store.go`) with tests.
- [x] T002 Go: `exposed`; fold by MAC with `previous` and `same_mac` (`store.go`) with tests.
- [x] T003 UI data: views, counts, grouping, ordering, short vendor, shared zone, ports text, absent
  (`discovery-data.ts`) with tests.
- [x] T004 UI: the screen (`Found.tsx`, `Found.module.css`), menu, details (`FoundDetails.tsx`),
  strings.
- [x] T005 Lab gate; screenshots desk and phone, light and dark, with production's data.
- [x] T006 Release; check SC-001…SC-004 in production; close #284.
