# Tasks: Network Discovery, Part 1

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Core

- [x] T001 Migration `0033_discovery.sql`
- [x] T002 Ranges (CIDR, /16 limit, estimate), port lists and suggestions; tests
- [x] T003 Pacer and scanner over a `Network` interface; fake-network tests (rate, TCP without ICMP)
- [x] T004 Real network (ping via `probe`, connect, reverse DNS, `/proc/net/arp`); ARP parser test
- [x] T005 Store: ranges, settings, devices, marks, expiry; tests
- [x] T006 Manager: queue, one at a time, schedule, overlap skipped, registering scans nothing; tests
- [x] T007 Adopt devices as hosts with suggested checks; tests

## Phase 2: API and configuration

- [x] T008 Routes, audit, contract, wiring in `cmd/epiak`; tests
- [x] T009 configio round trip; test

## Phase 3: UI

- [x] T010 Settings › Discovery screen
- [x] T011 Found screen
- [x] T012 Catalogs (server and UI, en and pt-BR), `screens.json`, audit labels

## Phase 4: Docs and verify

- [x] T013 Guide in both languages; backlog
- [ ] T014 Build, tests, lint on the lab
