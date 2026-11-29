# Tasks: Dependencies Between Any Objects

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Inventory

- [x] T001 References: parse, validate, normalise (host check to host); unified graph; cycle and existence checks for hosts and checks
- [x] T002 Nodes: references to keys; owned checks keep their host
- [x] T003 Removing a host, check or target drops references to it
- [x] T004 Tests: inventory (create, update, cycle, unknown, removal, host-check normalisation)

## Phase 2: Engine and cause

- [x] T005 Scenarios: check under check, host under check, dependency in maintenance; cause tie-break; spec 002/005 suites green

## Phase 3: API and files

- [x] T006 `GET /dependencies/candidates`; contract; error codes in the catalogs
- [x] T007 configio: file form, import order, round-trip test

## Phase 4: UI

- [x] T008 `DependsPicker`; host form; check form; catalogs en and pt-BR; unit test

## Phase 5: Docs and verify

- [x] T009 Guide (en, pt-BR), `docs/backlog.md`
- [x] T010 Lab: build, tests of touched packages, lint, full `go test ./...` once
