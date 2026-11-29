# Tasks: YAML Editor of the Whole Configuration

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Spec and server tests

- [x] T001 Spec, plan and tasks (this folder)
- [x] T002 configio test: a syntax error and an unknown field report `line N` (US2)

## Phase 2: Shared diff view

- [x] T003 `ConfigDiff.tsx`: `Diff` and `DiffView`, moved from `ConfigFile.tsx`; file screen unchanged

## Phase 3: The screen (US1, US3)

- [x] T004 `yamlError.ts` with tests (line from the detail)
- [x] T005 `YamlConfig.tsx`: export into textarea, preview, apply with the previewed text and hash
- [x] T006 Section `yaml` in group `advanced`, route, sections test
- [x] T007 Catalogs en and pt-BR, parity

## Phase 4: Docs and backlog

- [x] T008 Guide section (en and pt-BR), `docs/backlog.md` #84 to Done (spec 050)

## Phase 5: Checks

- [x] T009 Lab: configio and api tests, web lint, vitest, build, check
