# Tasks: Dependencies Suggested From Traffic

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Agent

- [x] T001 `agentproto.Connection`, `Results.Connections`
- [x] T002 `internal/agent/netconn`: parse `/proc/net/tcp{,6}`, outbound filter, window, loop; tests
- [x] T003 One goroutine in `cmd/epiak-agent/main.go`

## Phase 2: Server

- [x] T004 Migration `0032_traffic_deps.sql`; `internal/trafficdeps` (observe, suggest, dismiss); tests
- [x] T005 `agentsrv` passes `Results.Connections` on; wiring in `cmd/epiak/main.go`
- [x] T006 API routes, audit, contract; tests

## Phase 3: Screen and docs

- [x] T007 Host page section, `screens.json`, locales (en, pt-BR), audit label
- [x] T008 Guide (en, pt-BR), backlog
- [x] T009 Verification on the lab
