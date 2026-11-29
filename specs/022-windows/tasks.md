# Tasks: Windows Package

**Input**: [spec.md](spec.md), [plan.md](plan.md), ADR-0008, ADR-0011

## Phase 1: Package

- [x] T001 `defs/windows.yaml`: keep rules, charts, thresholds (FR-002 to FR-005)
- [x] T002 `testdata/windows-exporter.prom`: a scrape body with invented values
- [x] T003 `Auto` with windows_exporter series; `assignPackages` detects them (FR-001)
- [x] T004 `packages.load` lets two host packages share chart ids (FR-004)
- [x] T005 Tests: keeps only what it should, charts over the engine, thresholds fire and stay
  quiet, the automatic choice (`windows_test.go`, `packages_test.go`)

## Phase 2: Screens

- [x] T006 Overview and host page queries read the Windows names too (FR-006); vitest
- [x] T007 "Windows" in the package choice and catalogs; "ping only" / "checks only" wording
  (FR-007); vitest

## Phase 3: Docs and verify

- [x] T008 `docs/guide/windows.md` and `pt-BR/windows.md`; packages guide; backlog (FR-008)
- [x] T009 Build, tests of touched packages, lint, UI lint, vitest, build, check, one full
  `go test ./...` on the lab
