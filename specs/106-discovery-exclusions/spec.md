# Feature Specification: Addresses Discovery Never Scans

**Feature Branch**: `discovery-exclude`

**Created**: 2026-12-03

**Status**: Draft

**Input**: Issue #346. The maintainer, 2026-12-03: "Descoberta de rede deveria ter uma lista de
exclusão, com opção de IPs, range ou rede."

**Decisions this spec builds on**: ADR-0018 (discovery by unprivileged scans of registered
ranges), spec 065 and spec 077 (discovery and the list of devices found), spec 006 (everything
editable on a screen and in the configuration file), `docs/design/DESIGN.md` and
`docs/design/MESSAGES.md`.

## Why

A registered range is scanned whole. Some addresses in it must never be touched: a printer that
crashes when probed, a neighbour's equipment on a shared network, a block the administrator does
not own. Today the only answer is to ignore the device after it was found, which still probes it
on every scan.

## User Scenarios & Testing

### User Story 1 - Say what is never scanned (P1)

1. **Given** Settings › Discovery, **Then** there is a list "Never scanned", and each entry is one
   of: an address (`192.0.2.7`), a range of addresses (`192.0.2.10-192.0.2.20`) or a network
   (`192.0.2.0/28`), with an optional note saying why.
2. **Given** an entry that is not one of the three forms, a range whose end is before its start,
   or a network that is not IPv4 when the ranges are IPv4, **Then** it is refused with a sentence
   that says what to write, and nothing is saved.
3. **Given** an entry that covers a whole registered range, **Then** it is accepted with a warning
   in place that says the range will find nothing.
4. An entry is added, changed and removed as the other lists of the settings are (the form opens
   below the row; Create and Cancel for a new one, Save and Discard for an existing one), by an
   administrator, and each change is in the audit log.

### User Story 2 - An excluded address is left alone (P1)

1. **Given** a scan of a range (by the server or by an agent), **Then** no excluded address
   receives a probe of any kind: not the reachability probe, not a port, not a name lookup that
   sends a packet to it.
2. **Given** the passive listening (the neighbours the server already knows), **Then** an excluded
   address is not probed and not recorded.
3. **Given** a device already in the list of devices found whose address becomes excluded,
   **Then** it leaves the list at once (every view, the counters included); if the exclusion is
   removed, the next scan finds it again as new. A host that is already monitored is not touched:
   the exclusion is about discovery only, and its checks keep running.
4. **Given** a scan that skipped addresses, **Then** its summary says how many ("254 addresses,
   12 never scanned"), in the range's row and in the scan's record.

### User Story 3 - In the configuration file (P2)

1. The exclusions are part of the configuration export and import (the YAML and the file), under
   discovery, with their notes; an import shows them in the preview of what would change.

## Requirements

- **FR-001** One table for the exclusions (migration `0053`), each row: the entry as written, its
  first and last address as numbers for matching, the note, who created it and when.
- **FR-002** Matching is by address, whatever the form of the entry; overlapping entries are
  allowed. At most 256 entries.
- **FR-003** The check "is this address excluded" is made in one place that every path that sends
  a probe goes through (server scan, agent scan, passive follow-up, identification), with a test
  for each path that proves nothing is sent.
- **FR-004** An agent that scans for the server receives the exclusions with the scan's order and
  applies them itself; an agent that does not know them yet (an older version) is given a list of
  addresses with the excluded ones already removed, so it never needs to know.
- **FR-005** Every sentence in English and Brazilian Portuguese, following
  `docs/design/MESSAGES.md`. The screen follows `docs/design/DESIGN.md`: the list is "A list of
  things" in small (name, one line of facts, one action per row), the three kinds of button of the
  settings screens, text at most 72 characters wide.
- **FR-006** IPv4 only for now, as the ranges are; an IPv6 entry is refused with a sentence that
  says so.

## Success criteria

- **SC-001** Go tests: parsing of the three forms and of the refusals; matching; no probe is sent
  to an excluded address on each path; a found device leaves the list when excluded.
- **SC-002** A browser test: an administrator adds an address, a range and a network, sees them
  listed, sees a refused entry's sentence, removes one.
- **SC-003** The API has a screen for every write (the test of spec 006 that fails on a write
  without a screen passes).
