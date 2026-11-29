# Implementation Plan: Network Storm

**Branch**: `019-network-storm` | **Date**: 2026-11-13 | **Spec**: [spec.md](spec.md)

## Summary

One server setting, `vantage_hosts`, and three small changes that use it: the inventory makes
what is probed from the server depend on those hosts; the engine makes such an object wait for the
path's verdict before it opens an incident of its own; the scheduler runs the path's checks when
a probe starts to fail. The existing dependency machinery (`confirm`, `impacted`, `waiting`,
`releaseImpacts`, ADR-0005) does the holding; nothing is added to the incident model.

## Technical Context

- **Why the existing rules were not enough** (`internal/incident/engine.go`). `confirm` joins an
  object to an ancestor's incident when the ancestor is failing, and makes it wait (`waiting`)
  when the ancestor is failing but not confirmed. Both need the ancestor to have failed already.
  A probe that confirms at once (`ConfirmS` 0) before the path's own ping has failed finds
  nothing and opens its own incident; the later opening of the path's incident merges it, but the
  message was sent. So a dependency alone loses the race the issue shows (+0 against +7 s).
- **Server**: Go, SQLite (ADR-0007). Migration `0014_vantage_hosts.sql` adds
  `settings.vantage_hosts TEXT NOT NULL DEFAULT ''`, names joined by commas; a host name cannot
  hold a comma.
- **Settings** (`internal/settings`): `VantageHosts []string` (JSON array), validated as up to 8
  distinct names matching the inventory's host-name pattern.
- **Inventory** (`internal/inventory/nodes.go`): `Node.Probe` is set for hosts whose host check is
  not local, for checks that are not local, and for TLS expiry notices. `WithVantage(nodes,
  hosts)` appends the path hosts to the `Parents` of every `Probe` node and records them in
  `Node.Vantage`; it skips the path hosts, nodes that already descend from one, and nodes one
  depends on. It runs in `cmd/epiak/monitoring.go` before the engine reloads, so the engine
  needs no knowledge of settings.
- **Engine**: `confirm`, just before `openOwn`, asks `awaitNetwork`: wait while some vantage
  object has not reported after this object's failure began (up to `VantageWait`, 30 s from the
  failure's start), or failed less than `VantageQuiet` (60 s) ago. Waiting reuses `waiting`;
  `Tick` re-evaluates it every 5 s and a passing result of a vantage object settles it at once.
  `objState` gains `lastAt` and `badAt`. The micro-outages object inherits `Vantage`.
- **Scheduler** (`internal/checks`): when a check of a host that is not itself a path host
  begins to fail, `triggerVantage` runs the path hosts' host checks, next to the existing
  `triggerHost` of the check's own host (FR-012a of spec 002). Without it the evidence would
  arrive at the next scheduled ping, up to 30 s later.
- **API**: `PATCH /api/v1/settings` accepts `vantage_hosts` (array). No new route, so
  `screens.json` does not change. A refused value answers 400 with the settings' choice error.
- **UI**: Settings → Server → Alerts gets a text field that edits the list as names separated
  by commas.
- **Configuration file**: `configio` exports and imports `vantage_hosts` in `settings`.
- **Telegram** (`internal/notify/senders.go`): `telegram.call` bounds every call but
  `getUpdates` to 15 s.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | Two timestamps per object and one map in the engine; no new loop, process or dependency |
| III. API first | Settable through the settings API, on the Server screen, and in the file |
| V. Simple outside | Empty by default; nobody who does not name a path sees a difference |
| VII. One problem, one alert | The path's incident carries the failures it explains |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Label and hint in English and Brazilian Portuguese; guide in both |

## Decisions

- **Implicit dependency, not a per-check field.** Naming the path once covers every existing
  and future check; editing 40 checks to add `depends_on: gateway` would be the same rule written
  40 times, and would lose the same race.
- **Evidence, not a delay.** A fixed wait before every opening would slow every alert by the
  same amount whether the network is the cause or not. Waiting for the path to report after the
  failure costs a few seconds when the scheduler asks it to, and nothing when the confirmation
  time is already longer.
- **Quiet time counted from the path's last failing result**, not from its incident's closing, so
  it also covers a path host whose own confirmation time never opened an incident.
- **No burst guard, no rate limit** (see the spec's Assumptions).

## Project Structure

```text
internal/db/migrations/0014_vantage_hosts.sql
internal/settings/settings.go, settings_test.go    # field, validation, read and write
internal/inventory/nodes.go, vantage_test.go       # Probe, Vantage, WithVantage
internal/incident/engine.go, network_test.go       # awaitNetwork; the replay of the issue
internal/checks/checks.go, checks_test.go          # triggerVantage
internal/api/settings.go, vantage_test.go          # PATCH field
internal/configio/configio.go, configio_test.go    # export and import
internal/notify/senders.go, notify_test.go         # 15 s per Bot API call
cmd/epiak/main.go, monitoring.go                   # wiring
web/app/src/routes/settings/Server.tsx             # the field
web/app/src/locales/{en,pt-BR}.json                # label and hint
docs/guide/incidents.md, pt-BR/incidents.md, ui.md # the guide
docs/backlog.md                                    # done, and the follow-ups
```
