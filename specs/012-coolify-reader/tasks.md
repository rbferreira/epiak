# Tasks: Coolify Reader

**Input**: [spec.md](spec.md), [plan.md](plan.md), spec 005

## Phase 1: Foundation

- [x] T001 Migration `0013_coolify.sql`: `coolify_instances` and the host columns
- [x] T002 `bench/coolifysim/sim`: the simulator with scenarios (healthy, app-exits,
  server-unreachable, api-down, unauthorized), recording non-GET and the requests
- [x] T003 `internal/coolify` client: GET only, Bearer, TLS pin or authority, streaming decode,
  flexible types; tests incl. non-GET never sent, secrets never decoded, odd types

## Phase 2: Reader

- [x] T004 `internal/coolify` snapshot, status parsing, series (FR-004, FR-006, FR-009)
- [x] T005 `internal/coolify` store (sealed token, validation) and manager/reader (stale on
  failure, `coolify:<name>` report)
- [x] T006 `internal/inventory/coolify.go`: sync, preview, adopt servers, dependencies, ran, hosts
  map; `Host.Coolify`, `Nodes` parent; tests
- [x] T007 `cmd/epiak/coolify.go` and wiring in `main.go` and `monitoring.go`; the end-to-end test
  against the simulator: an app exits, incident opens, recovers, closes

## Phase 3: Package, API, file

- [x] T008 Package `coolify.yaml`, source `coolify`, chart kinds `server` and `resource`
- [x] T009 `internal/api/coolify.go` and error mapping; tests
- [x] T010 `internal/configio/coolify.go` export, import, placeholder; test

## Phase 4: Screens and docs

- [x] T011 Settings > Coolify, new-instance screen, routes, `screens.json`, catalogs (en, pt-BR),
  server catalogs (messages, reasons, threshold names, chart words)
- [x] T012 Guide `coolify.md` (en and pt-BR): token permission, read-only, matching hosts, states
- [x] T013 Backlog note; `docs/guide/packages.md` mention

## Phase 5: Verify

- [x] T014 Build, tests of the touched packages, lint, UI lint, tests and check
- [x] T015 One full `go test -count=1 ./...` on the lab
