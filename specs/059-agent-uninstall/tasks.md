# Tasks: Uninstall the Agent From the UI

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Protocol

- [x] T001 `agentproto/uninstall.go`: type, feature header, result states; additive fields in
  `Request` and `Results`; round-trip test
- [x] T002 Agent sends `Epiak-Agent-Features: uninstall` on the stream request (`agent/conn`)

## Phase 2: Agent

- [x] T003 `agent/uninstall`: runner with the fixed transient-unit removal; tests (order, failure,
  one at a time, no server input)
- [x] T004 `cmd/epiak-agent`: handle `TypeUninstall`, report `done`/`failed`

## Phase 3: Server

- [x] T005 `agentsrv/stream.go`: record the feature; `CanUninstall` in `agents.go` list
- [x] T006 `agentsrv/uninstall.go`: pending request, `Uninstall` (send and wait 60 s),
  `recordUninstall` (done -> `Revoke`, failed keeps), late done, one-hour expiry
- [x] T007 `Revoke`: delete the agents row, host's actions and local checks, `Reconcile`,
  `Changed`; tests
- [x] T008 `api/agent_uninstall.go`: admin route, revoke only, 409s, audit; contract in
  `contracts/rest-api.yaml`; locale codes in `locales/*.json`

## Phase 4: UI

- [x] T009 `AgentUninstall.logic.ts` + test; `AgentUninstall.tsx` dialog (confirm names the host,
  offline and too-old states show the manual command, Revoke only)
- [x] T010 Host page: the action in the agent section for administrators; catalogs en and pt-BR

## Phase 5: Docs and verify

- [x] T011 `docs/guide/agent.md` and pt-BR: remove and uninstall section; `docs/backlog.md` #82 to Done
- [x] T012 Lab: targeted go build/test/lint, UI lint/vitest/build/check, full `go test ./...` once
