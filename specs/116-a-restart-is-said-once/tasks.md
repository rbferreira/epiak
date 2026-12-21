# Tasks: A restart is said once

## Slice A: the agent says its machine is shutting down (#472)

- [x] A1 `internal/agent/leaving`: `Kind(ctx)`, the deciding functions and their table tests
- [x] A2 `conn.Client.Leave` and its test
- [x] A3 `cmd/epiak-agent`: ask and send after `sys.Stop()`, before waiting for the goroutines
- [x] A4 `internal/agentdist/install.sh`: the unit already has `After=` and `Wants=network-online.target`; unchanged
- [x] A5 `agentsrv`: `Config.Leaving` and `Config.Returned`; the heartbeat records the `shutdown` event and calls `Leaving`; the stream calls `Returned`; tests
- [x] A6 `cmd/epiak`: both wired to the engine
- [x] A7 Wording of the `shutdown` event: chart events (Go kind list, `charts/events.ts`, both catalogs), test
- [x] A8 Docs: `agent.md` (en, pt-BR) and the heartbeat contract of spec 003
- [x] A9 Lab: gofmt, vet, the tests of the touched packages, the interface checks, the arm64 build

## Slice D: the screens say "restarting" (#472)

- [x] D1 `internal/api`: `Engine.Restarting()`; `GET /settling` carries `restarting`; the overview counts `restarting`; a check's page says it
- [x] D2 `healthscore` leaves a restarting host out; the planned-incident test of the health score follows maintenance; `statuspages` shows it as maintenance; the MCP overview description says it
- [x] D3 Contracts: `/overview` (spec 004), `/settling` (spec 101), the object states (spec 002)
- [x] D4 Go tests: an API test with one window and one restarting object; the health score
- [x] D5 `web/app`: `StateBadge` (tone of maintenance, label by kind), `silenced`, rank, views, rule, counters, Panel, map and tree
- [x] D6 `settlingModel.ts`: `restartingLine`, `restartStateKey`, `restartKindOf`; `SettlingLine` says the line; vitest tests
- [x] D7 Catalogs (`en`, `pt-BR`) and the guide (`incidents.md`, both languages)
- [x] D8 Lab: gofmt, vet, the API tests, lint, tsc, vitest

## Slice E: where a check lands (#473)

- [x] E1 `internal/checks`: the last three connected server runs of tcp, http and tls checks; `Scheduler.Landings()`, `SetLandingChanged`; forgotten with the check; table tests
- [x] E2 `internal/inventory`: `WithLandings`, `HostAddresses`; table tests (one host, IP compare, loopback, own host, cycle, host's own check)
- [x] E3 `cmd/epiak`: `monitoring.nodes` applies `WithLandings` after `WithVantage`; `landingSoon` reloads through `applySoon`, at most once every 10 s; test
- [x] E4 `internal/api`: `lands_on` on `GET /checks/{id}` and the list; test
- [x] E4b Contract of the check (`lands_on` in the view of spec 092's `rest-api.yaml`)
- [x] E5 `web/app`: the line on the check's page; catalogs; guide (en, pt-BR)
- [x] E6 Lab: gofmt, vet, tests, golangci-lint, eslint, tsc, vitest, catalogs
