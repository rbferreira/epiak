# Tasks: Plugins, the Host and the Go Kit

## Phase 1: Spec
- [x] T001 spec, plan, tasks, contract

## Phase 2: The host (`internal/plugin`)
- [x] T002 wazero dependency pinned; ABI types, validation, `Inspect` with refusal reasons
- [x] T003 runtime: limits, per-call instance, log and stdout caps
- [x] T004 `epiak.http`: approval, redirects, cap, TLS
- [x] T005 signing: verification, embedded (empty) key, `tools/signplugin`
- [x] T006 fixtures built at test time; tests of the ADR's Confirmation list
- [x] T007 boundary test: only `internal/plugin` imports wazero (and depguard rule)

## Phase 3: Storage and the seam
- [x] T008 migration 0035; the store (sealed secrets, folder scan)
- [x] T009 `inventory.SyncPlugin`, link on hosts, nodes parent `plugin:<name>`
- [x] T010 manager, hooks, source-failure incident; end-to-end test with the example

## Phase 4: API, configuration, screen
- [x] T011 API routes (contract), audit, activation rules
- [x] T012 configio round trip
- [x] T013 Settings › Plugins screen, catalogs (en, pt-BR), screens.json
- [x] T014 server messages in `locales/`

## Phase 5: The kit
- [x] T015 `pluginkit`: kit, http, log, harness
- [x] T016 template with AGENTS.md; example plugin
- [x] T017 JSON Schema; the guide (en, pt-BR)

## Phase 6: Close
- [x] T018 docs/guide pages, backlog, size and ADR-0011 note
- [ ] T019 full lab run
