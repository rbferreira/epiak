# Tasks: Proxmox VE and Coolify as Plugins

## Phase 1: Spec
- [x] T001 spec, plan, tasks

## Phase 2: The plugins
- [x] T002 `plugins/` module; `plugins/proxmox` (describe, test, discover) and its native tests
- [x] T003 `plugins/coolify` and its native tests
- [x] T004 `make plugins`; `plugintest.Official`

## Phase 3: The proof
- [x] T005 Proxmox VE: plugin through the host against `bench/pvesim` vs the built-in reader (spec 005 scenarios)
- [x] T006 Coolify: plugin through the host against the simulator vs the built-in reader (spec 012 scenarios)
- [x] T007 Hosts, dependencies, pings: `SyncPlugin` vs `SyncProxmox`/`SyncCoolify`; known differences pinned
- [x] T008 TLS pinning, read-only token, GET only, planted secrets, limits (time, memory) measured

## Phase 4: Shipping and docs
- [x] T009 Size cost of embedding measured on the lab (`make size`), decision written in the spec
- [x] T010 Guide section (en, pt-BR)
- [x] T011 `docs/backlog.md`
- [ ] T012 Lint of the touched packages; one `go test -count=1 ./...` on the lab
