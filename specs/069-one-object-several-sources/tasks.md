# Tasks: One Object From Several Sources

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Storage and matching

- [x] T001 Migration 0036: `host_identifiers`, `host_matches`
- [x] T002 Plugin members carry addresses and identifiers; the sync stores them; plugins adopt on name and address
- [x] T003 `match.go`: suggestions, automatic link, confirm, dismiss, undo; audit entries from the caller
- [x] T004 Tests: name and address link by themselves, machine-id suggests, shared MAC does not, undo splits, dismissal stays

## Phase 2: The agent

- [x] T005 `agentproto.Identity` and the heartbeat field; the agent collects it; the server stores it
- [x] T006 Tests: collection filters, server stores and matches

## Phase 3: API and screens

- [x] T007 Routes, contract, screens.json, API tests
- [x] T008 Hosts screen panel and the host page section; locales en and pt-BR; UI tests

## Phase 4: Docs and verify

- [x] T009 Guide in both languages; backlog; full run on the lab
