# Implementation Plan: Uninstall the Agent From the UI (spec 059)

**Input**: [spec.md](spec.md). Decisions: ADR-0008, spec 003.

## Shape

```
host page (Uninstall dialog)
  -> POST /api/v1/hosts/{name}/agent/uninstall {revoke_only}
       server: check agent + feature, store pending request, send {type: uninstall, uninstall_id}
       server: wait <= 60 s for the agent's answer (results route)
  agent: handler.Request(uninstall) -> uninstall.Runner.Start
       systemd-run --unit=epiak-agent-uninstall --collect sh -c "sleep 10; systemctl disable --now ...; rm ...; daemon-reload"
       POST /agent/v1/results {uninstall: {id, state: done|failed, error}}
  server results route -> recordUninstall: done -> Revoke (delete agents row, Reconcile, Changed, audit)
```

No migration. In-memory pending map on the server (FR-006).

## Files

New:
- `specs/059-agent-uninstall/*` (this spec)
- `internal/agentproto/uninstall.go`: `TypeUninstall`, `HeaderFeatures`, `FeatureUninstall`,
  `UninstallResult` and its states.
- `internal/agent/uninstall/uninstall.go` (+ `_test.go`): `Runner` with an injectable command
  runner and `LookPath`; the fixed removal script; one request at a time.
- `internal/agentsrv/uninstall.go` (+ `_test.go`): `Uninstall` (request + wait), `recordUninstall`,
  `Revoke`, `CanUninstall`, pending map.
- `internal/api/agent_uninstall.go`: the handler, body decoding, audit, error mapping.
- `web/app/src/components/AgentUninstall.tsx`: the dialog; the host page renders it. Its pure helper
  (which mode the dialog offers for a given agent view) in `AgentUninstall.logic.ts`, with a test.

Small additive edits to shared files:
- `internal/agentproto/agentproto.go`: `Request.UninstallID`, `Results.Uninstall` (two fields).
- `internal/agentsrv/stream.go`: read the features header; `stream.uninstall` field.
- `internal/agentsrv/agentsrv.go`: `uninstall` pending field on `Service`, initialised in `New`.
- `internal/agentsrv/agents.go`: `results()` calls `recordUninstall`; `Agent.CanUninstall` in `list()`.
- `internal/api/agents.go`: one route line; `agentError` cases for the new errors.
- `internal/agent/conn/conn.go`: set the features header on the stream request.
- `cmd/epiak-agent/main.go`: `case agentproto.TypeUninstall` in `Request`; the runner field.
- `locales/en.json`, `locales/pt-BR.json`: `agent_too_old`, `agent_no_answer`,
  `agent_uninstall_failed`, `agent_not_uninstallable`? (only the codes the server returns).
- `web/app/src/locales/en.json`, `pt-BR.json`: UI strings with parity.
- `web/app/src/routes/Host.tsx`: the agent section offers the action (admin).
- `docs/guide/agent.md`, `docs/guide/pt-BR/agent.md`: the section "Repair, remove, uninstall".
- `docs/backlog.md`: item #82 to Done, "spec 059", 2026-11-15.
- `specs/059-agent-uninstall/contracts/rest-api.yaml`: the route (TestContract).

## Decisions taken in the spec (see its Assumptions)

- Transient unit for the removal, not the agent's own `systemctl` (killed before it reports).
- Feature header, not the version, tells whether the agent understands the request.
- Revocation deletes the `agents` row; no "removed" state.
- 60 s wait; late `done` still revokes.

## Tests (run on the lab)

- `agentproto`: round-trip of the new fields; an old-shape request decodes unchanged.
- `agent/uninstall`: one `systemd-run` call with the documented commands in order; `systemd-run`
  missing -> `failed`; a second request while running is ignored; the script has no argument from the
  server.
- `agentsrv`: CanUninstall false without the header / offline; request not sent to old streams;
  `done` for the pending id revokes (agents row gone, stream closed, Changed called, audit);
  `done` for an unknown id ignored; `failed` keeps the agent; late `done` after a timeout revokes;
  pending after one hour ignored; local checks and actions of the host removed.
- `api`: admin only; 409 for offline and too old; revoke only; audit record; contract test passes.
- UI: `AgentUninstall.logic.test.ts` (which mode the dialog shows); lint, build, `npm run check`.

## Verification

`go build ./...`, `go test -count=1` on `internal/agentproto`, `internal/agent/...`,
`internal/agentsrv`, `internal/api`, `cmd/epiak-agent`; `golangci-lint run` on those; `npm run lint`,
`npx vitest run`, `npm run build`, `npm run check`. Full `go test ./...` once at the end.
