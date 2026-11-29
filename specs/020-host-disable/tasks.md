# Tasks: Disable a Host

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Storage and engine

- [x] T001 Migration `0015_host_disable.sql`; `Host.Disabled`, `Host.StoppedNormal`; read and written
- [x] T002 `inventory.Node.Host/Disabled`; `Nodes` sets them; `Enabled` skips a disabled host's checks
- [x] T003 Engine: disabled nodes (no reports, state `disabled`, incidents close as `disabled`
  with the actor), `Muter`; tests for each "does not alert" case (check, threshold series, agent
  liveness, reader state), enable, mute
- [x] T004 Readers: syncs keep the flags and never recreate; `StoppedOK` in the changes; tests

## Phase 2: Wiring and API

- [x] T005 `cmd/epiak`: `Host` on targets and agent nodes, reader reports for `stopped_normal`,
  mute set
- [x] T006 `PATCH /hosts/{name}` fields, audit, `DisabledBy`; overview counts; tests incl.
  permissions
- [x] T007 Bulk disable/enable on hosts sets the flag; preview; tests that bulk and single agree
- [x] T008 `configio` export/import; tests

## Phase 3: Screens and docs

- [x] T009 Host page: Disable/Enable, Stopped is normal; `disabled` badge, Hosts counter, overview;
  removal dialog for reader hosts; bulk dialog text; UI tests; catalogs en and pt-BR
- [x] T010 Guide in both languages; backlog

## Phase 4: Verify

- [ ] T011 Lab: build, touched packages, `-race -count=3` on incident, lint, UI lint/vitest/build/check,
  one full `go test ./...`
