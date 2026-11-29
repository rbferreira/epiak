# Tasks: Designed PDF of the Availability Report

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Print palette and page

- [x] T001 `tokens.css`: light print palette under `@media print` on `:root:root`
- [x] T002 `Availability.module.css`: `@page` (A4, margins, brand, page counter); print-only hiding

## Phase 2: Cover and outages

- [x] T003 `Availability.tsx`: print-only cover replacing `printHead`
- [x] T004 `Availability.tsx`: print-only per-object outage sections
- [x] T005 `Availability.module.css`: show them in print, break rules, table header repeat

## Phase 3: Catalogs and checks

- [x] T006 `en.json` and `pt-BR.json` keys; reword `availability.pdf_explain`
- [x] T007 Lint, vitest (parity), build, check on the lab

## Phase 4: Integration

- [x] T008 Backlog: move #86 to Done in `docs/backlog.md` (spec 054)
