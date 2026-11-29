# Tasks: Agent Address

**Input**: [spec.md](spec.md), [plan.md](plan.md), ADR-0008

## Phase 1: Server

- [x] T001 Migration `0009_agent_url.sql`: `settings.agent_url`, empty by default
- [x] T002 `internal/settings`: `AgentURL` read, written and validated (empty or `https://` with a
  host, no user, query, fragment or path other than `/`); tests for each refused shape and for
  the round trip (FR-001, FR-003)
- [x] T003 `internal/api/settings.go`: `agent_url` in `PATCH /settings`, audited with the other
  fields (US2)
- [x] T004 `internal/api/agents.go`: the command's address is the agent address, else the public
  address, else the request's host, without a trailing slash; test of the three cases and that a
  link for people still uses the public address (FR-002, FR-004, SC-002)
- [x] T005 `internal/configio`: `agent_url` exported and imported; a file without it leaves it
  unchanged; test (FR-005)

## Phase 2: Screen and docs

- [x] T006 Server screen: the field in the address group, example and hint in both catalogs
  (FR-005)
- [x] T007 Agent guide, English and Brazilian Portuguese: when to set the agent address, the
  `curl: (90)` symptom; settings list in the UI guide (FR-006)
- [x] T008 Backlog: the item marked done

## Phase 3: Verify

- [x] T009 `make check` on the lab (lint, tests, vuln, licenses, UI lint, tests, build, catalogs, budget)
- [ ] T010 Production: release, set the agent address to `https://10.100.1.210:8443`, install
  the agent on `agent-box` with the command pasted as given (SC-001)
