# Tasks: Security of Stored and Reported Data

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Host text is data (#93)

- [x] T001 `internal/untrusted`: `Fence`, `Neutralise`, `Rule`; test with a forged closing fence
- [x] T002 Bundle Markdown fences reasons, candidate texts and labels; test: "ignore previous
  instructions" and a forged fence end inside one fence, JSON form unchanged
- [x] T003 System prompts and MCP instructions carry the rule; tests
- [x] T004 MCP tool JSON results fence host-sourced strings; tests (shape, untouched result);
  `TestMCP` compares through the fence

## Phase 2: Agent history (#96)

- [x] T005 `agentsrv.PruneHistory` and its wiring in the daily history job; test with the fake clock
- [x] T006 `DeleteHostTx` deletes the host's agent rows; test: a host created again starts clean

## Phase 3: Stored credentials in URLs (#99)

- [x] T007 `secrets.RedactURL`; `url_has_credentials` on channel, cluster, instance; export redacted;
  test that no response leaks the password and that saving clears it
- [x] T008 Warning on the three edit screens, `en` and `pt-BR`
- [x] T009 One startup warning per object; test

## Phase 4: Docs and verify

- [x] T010 Guides in both languages; contract schemas; backlog Done table
