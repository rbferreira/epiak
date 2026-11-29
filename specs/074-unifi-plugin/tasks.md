# Tasks: UniFi Network Equipment through a Plugin

## Part 1 — the plugin

- [x] T001 `plugins/unifi/main.go`: describe, test, discover
- [x] T002 `plugins/unifi/read.go`: client, devices, states, parents, addresses, identifiers, labels
- [x] T003 `plugins/unifi/read.go`: `metricsOf` (device, uplink, ports, radios, WANs)
- [x] T004 `plugins/unifi/read.go`: clients behind the `clients` setting
- [x] T005 `plugins/unifi/main_test.go`: fake console, the scenarios of US1–US3, GET only, no key in output, contract
- [x] T006 `Makefile`: build `unifi` with the official plugins
- [x] T007 Lab: the module against the real console (five devices, the dependencies of SC-001)
- [x] T008 Lab gate; merge (PR #234); install in production with the maintainer's key (active since v0.0.24, 2026-11-17)

## Part 2 — series and package

- [x] T009 `internal/plugin`: sink, hosts from `Sync`, parse, prefix, labels, cap, stale; status `series`/`dropped`
- [x] T010 `internal/packages`: `source: plugin`, `PluginCharts`, thresholds
- [x] T011 `internal/packages/defs/unifi.yaml`
- [x] T012 host page and panel: plugin charts; i18n
- [x] T013 tests; lab gate; release; check SC-003 in production: 5 devices, uplinks as dependencies, 191 series
