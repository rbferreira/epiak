# Plan: Addresses Discovery Never Scans

Spec: `spec.md`. ADR-0018 (unprivileged scans of registered ranges) is not changed: the exclusions
only remove addresses from what a scan sends.

## Where the check lives (FR-003)

`internal/netscan` gets `Exclusions` (sorted, merged spans of IPv4 numbers) with `Contains`,
`Filter`, `CountIn`, and the parser of the three forms (`ParseEntry`). `Scanner.ScanExcluding` is
the only function that sends probes; it drops excluded addresses before the first probe and checks
again inside `probe`, before the echo, the ports and the three name lookups. `Scan` is
`ScanExcluding` with no exclusions. Every sender goes through it:

| Path | How it reaches the check |
|---|---|
| Server scan (`Manager.RunNext`) | `ScanExcluding` with the stored exclusions |
| Passive follow-up (`HandleNeighbor`, `RunPassive`) | not queued when excluded; `ScanExcluding` again when the probe runs |
| Identification (reverse DNS, mDNS, NetBIOS) | inside `probe`, after the check |
| Agent scan | `ScanJob.Exclude` carries the entries; the agent's `Runner` uses `ScanExcluding` |
| Storing what was found (`Store.upsert`) | drops excluded addresses, so a scan that was running when an entry was added records nothing for it |

## Agents (FR-004)

A new feature `scan_exclude` is announced by the agent. An agent without it cannot be given the
entries, and an older agent only understands a CIDR, so it cannot be given a list of addresses
either (it also refuses a CIDR sub-range that does not hold its own address). So a scan of a range
that has an exclusion, handed to an agent without the feature, is skipped with the reason
`agent_exclusions_unknown` and recorded on the range, as an offline agent's is. Ranges with no
exclusion in them keep working for every agent. This differs from the letter of FR-004 and is
reported.

## Storage

Migration `0053_discovery_exclusions.sql`: table `discovery_exclusions` (entry, first and last
address as integers, note, created by and at, version) and `discovery_ranges.last_scan_skipped`.
Adding or changing an entry deletes the found devices inside it, in the same transaction (every view
and counter reads that table). Hosts are never touched.

## API, audit, configuration

`GET/POST /discovery/exclusions`, `PATCH/DELETE /discovery/exclusions/{id}` (If-Match), admin only;
audit `discovery.exclusion_create|update|delete`. A range shows `excluded` (its addresses that are
excluded now) and `last_scan_skipped`. An exclusion shows `covers` (ranges it wholly covers: the
screen's warning). Configuration: `discovery.exclude`, a map by entry with `note`; the import
preview lists added, changed and removed entries.

## Screen

`DiscoveryExclusions.tsx`, a section after the rules, built as the rules are (list, form opening
below the row, Create/Cancel, Save/Discard, Remove with confirmation). `exclusionKind` in
`discovery-data.ts`. Strings in both languages. Range row: "254 addresses, 12 never scanned".

## Tests

Go: parsing and refusals; matching and merging; per path, a fake network that fails the test on any
probe to an excluded address (server scan, passive, names, agent job and Validate, store upsert);
device leaves the list; API; configuration round trip; migration. vitest: `exclusionKind`. One
Playwright spec: `discovery-exclusions.spec.ts`.
