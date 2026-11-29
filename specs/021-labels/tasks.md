# Tasks: Labels

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Server

- [x] T001 Migration `0016_label_colors.sql`
- [x] T002 `inventory/labels.go`: rule, palette, colours, pairs; `validateHost` uses the rule; the
  message states the rule; `Host.RunsOn`; tests
- [x] T003 `api/labels.go`: `GET /labels`, `PUT /label-colors`; tests of the shape, the
  permission, the audit and the refusals; `contracts/rest-api.yaml`; `screens.json`
- [x] T004 `configio`: `label_colors` round trip; tests

## Phase 2: UI

- [x] T005 `forms/labels.ts` and tests (rule, suggestions, new values)
- [x] T006 `Combobox`, `LabelsInput`; used by host, new host, bulk bar, target; tests of the logic
- [x] T007 `LabelChip`, `useLabels`; host page and Hosts table use them
- [x] T008 Settings → Labels
- [x] T009 Hosts: Labels and Runs on columns, sort by label and by parent, phone line; tests
- [x] T010 Catalogs (server and UI, en and pt-BR), DESIGN.md, guide en and pt-BR, backlog

## Phase 3: Verify

- [x] T011 Lab: build, tests of touched packages, golangci-lint, UI lint, vitest, build, check,
  one full `go test ./...`
