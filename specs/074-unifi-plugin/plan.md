# Implementation Plan: UniFi Network Equipment through a Plugin

**Spec**: `specs/074-unifi-plugin/spec.md` · **ADRs**: 0017, 0018 · **Branch**: `unifi-reader`

## Part 1 — `plugins/unifi`

- `plugins/unifi/main.go`: describe (settings of FR-002, `Hosts: ["url"]`), test, discover, as
  `plugins/proxmox`.
- `plugins/unifi/read.go`: a client over `pluginkit.Get` with `X-API-KEY`; `self` for the test
  (site check, the administrator's role for the information line), `stat/device` for the devices,
  `stat/sta` only with `clients` on. Pure functions turn the JSON into objects and the exposition
  text (`metricsOf`), so the tests need no console.
- `plugins/unifi/main_test.go`: a fake console (synthetic data: RFC 5737 addresses, documentation
  MACs `00:00:5e:00:53:xx`) for discover, states, parents, refused key, unknown site, clients on and
  off, no request but GET, the key never in the output; `TestContract` through the harness.
- `Makefile`: `PLUGINS := proxmox coolify unifi`.
- Lab: `plugin-e2e`-style run of the built module against the real console from the lab.

## Part 2 — series from plugins and the `unifi` package

- `internal/plugin`: the `Sync` hook returns each object's host, and a `Sink` (the store's appender) in the
  manager; after a successful sync the reader parses each object's `metrics` with Prometheus'
  `textparse`, keeps names with the plugin's prefix, sets `host`, `plugin`, `id`, caps at 20 000,
  appends at the read time and marks what vanished stale (the Coolify reader's pattern). Status
  gains `series` and `dropped`.
- `internal/packages`: `source: plugin` with `plugin: <name>`; `PluginCharts(host, plugin, id)`
  chooses charts whose `for` is the id's prefix; the host page and the panel add them as they add
  Coolify's. Thresholds load like the other packages'.
- `internal/packages/defs/unifi.yaml`: the charts and thresholds of User Story 5.
- `cmd/epiak`: wire the sink; `pluginSync` returns the sync's `Hosts` map.
- i18n for the chart and threshold names; tests: parse, prefix, cap, staleness, charts for a kind.
