# Tasks: Network Discovery, Part 2

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Core

- [x] T001 Migration `0034_discovery_identify.sql`
- [x] T002 OUI table, parser and downloader; tests (off = zero requests, failure kept, monthly)
- [x] T003 mDNS and NetBIOS lookups, paced with the probes; encoder and parser tests; rate test
- [x] T004 Type and OS guess; table-driven test
- [x] T005 Store: effective values, edits, new device record, seen, IPv6 attach; tests
- [x] T006 Rules: store, matching, apply after a scan with package and labels; tests
- [x] T007 Passive discovery: netlink parser, Linux watcher, no-op elsewhere, manager filter; tests

## Phase 2: API and configuration

- [x] T008 Routes, audit, contract, wiring in `cmd/epiak`; tests
- [x] T009 configio round trip of the switches and rules; test

## Phase 3: UI

- [x] T010 Settings › Discovery: switches, status, rules
- [x] T011 Found screen: vendor, type, OS, details, edit, new highlight
- [x] T012 Timeline: *New device* entries
- [x] T013 Catalogs (server and UI, en and pt-BR), `screens.json`, audit labels

## Phase 4: Docs and verify

- [x] T014 Guide in both languages; backlog
- [x] T015 Build, tests, lint on the lab
