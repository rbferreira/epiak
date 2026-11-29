# Implementation Plan: Network Discovery, Part 2

**Branch**: `discovery-2` | **Date**: 2026-11-16 | **Spec**: [spec.md](spec.md)

## Summary

`internal/discovery` grows: an OUI table and its downloader, mDNS and NetBIOS lookups on the
`Network` interface, a type and OS guess, edits, rules, the new-device record, and a neighbor
watcher. Migration `0034_discovery_identify.sql` adds the columns and the rules table. The API,
configio and the two screens carry it, and the overview's timeline gets its second kind of entry.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. One binary | Standard library plus `golang.org/x/sys` and `golang.org/x/net/dns/dnsmessage`, both already in `go.mod` |
| III. API first | Routes in `contracts/`, a screen for every write |
| V. Light | The OUI table is a map of about 40,000 entries read once; nothing runs while the switches are off |
| VI. Secure by default | Vendor download and passive discovery are off; rules are written by an administrator; audited |
| VIII. Written first | This spec, plan and tasks |
| IX. Global | Texts in en and pt-BR |

## Decisions

- **OUI** (`oui.go`): `OUI` is a map from the first three bytes to the organisation, parsed from the
  IEEE CSV; `OUIUpdater.Refresh` does the download with an injected `*http.Client` and clock,
  writes `<data>/oui.csv` through a temporary file, and records the outcome in
  `discovery_settings` (`oui_updated_at`, `oui_entries`, `oui_error`, `oui_error_at`) without
  touching the settings' version. `Manager.Tick` calls it; with the switch off it returns first.
- **Network** gains `MDNS`, `NetBIOS` and `IPv6Neighbors`. The scanner takes a pacer slot before each
  of the two name lookups, so they count against the rate. Pure encoders and parsers
  (`dnsmessage`, a node-status parser) are tested on bytes.
- **Guess** (`guess.go`): pure `GuessType(ports, vendor, names)` returning type and OS.
- **Store**: edits live in their own columns (`vendor_edit`, `name_edit`, `type_edit`) that `Upsert`
  never writes; the device's effective values are computed when read, with the OUI table the store
  holds (`atomic.Pointer`). `new_at` is set on the insert of a device whose address and MAC are
  both unseen; `fresh` is cleared by `seen`, a mark, an edit or an adoption.
- **Rules** (`rules.go`): table `discovery_rules` (range by id, ports and labels as JSON); matching
  is a pure function; `Manager.ApplyRules` runs after a scan and a passive probe, adopting through
  `adoptOne` extended with an optional package and labels.
- **Passive** (`neigh.go`, `neigh_linux.go`, `neigh_other.go`): a portable parser of netlink neighbor
  messages, a Linux socket subscribed to `RTMGRP_NEIGH` (and a dump for IPv6), a no-op elsewhere. The
  Manager starts the watcher while the setting is on, filters by registered ranges, debounces, and
  probes one address through the same scanner, serially with scans.
- **API**: extends `PATCH /discovery/devices/{id}`, `GET/PUT /settings/discovery`, adds
  `/discovery/rules` and `/discovery/new-devices`.
- **configio**: `discovery:` gains `vendor_registry`, `passive` and `rules` keyed by name.
- **UI**: Settings › Discovery gets the two switches with their status and a rules section
  (`DiscoveryRules.tsx`); the Found screen gets vendor, type and OS columns with their hint, a
  details panel (edit, rule, IPv6), and the *new* highlight; `Timeline.tsx` merges the new-device
  entries.

## Files

- `internal/db/migrations/0034_discovery_identify.sql`
- `internal/discovery/`: `oui.go`, `names.go`, `guess.go`, `rules.go`, `neigh.go`, `neigh_linux.go`,
  `neigh_other.go`, changes to `network.go`, `scan.go`, `store.go`, `manager.go`, `adopt.go`, tests
- `internal/api/discovery.go`, `internal/configio/discovery.go`, `cmd/epiak/main.go`
- `locales/*.json`; `web/app/src/routes/Found.tsx`, `Timeline.tsx`, `discovery-data.ts`,
  `routes/settings/Discovery.tsx`, `DiscoveryRules.tsx`, `screens.json`, UI catalogs
- `docs/guide/discovery.md` and `pt-BR/`, `docs/backlog.md`
