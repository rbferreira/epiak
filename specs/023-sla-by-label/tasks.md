# Tasks: Availability report by label

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Logic

- [x] T001 `availability-data.ts`: `readLabels`, `withLabels`, `choiceBase`, `labelled`,
  `reportObjects`; unit tests for the union, the default base, malformed parameters and the
  URL round trip (FR-001, FR-002, FR-003, US2)

## Phase 2: Screen and texts

- [x] T002 `Availability.tsx`: labels in the URL, the picker's Labels group, the chips with remove,
  covered hosts shown and locked, "All hosts" and "Clear" also clear labels, print heading names
  the labels (FR-003, FR-005)
- [x] T003 `Availability.module.css`: chip row and the Labels group
- [x] T004 Catalogs: every new key in `en.json` and `pt-BR.json` (FR-007)
- [x] T005 Guide, English and Brazilian Portuguese: the Availability section of `ui.md` (FR-007)

## Phase 3: Verify

- [x] T006 UI lint, unit tests, build and catalog check on the lab

## Revision 2026-11-14: usability

- [x] T007 `labelKeys` and `chosenIn` with unit tests (FR-008)
- [x] T008 `Availability.tsx`: a control per label key, chips with "Clear labels", hint line,
  default of every host, objects list without the Labels group (FR-008 to FR-010, FR-012)
- [x] T009 CSS: two toolbar rows, wide outage column (FR-011)
- [x] T010 Catalogs (en, pt-BR) and the guide in both languages
- [x] T011 Verify on the lab: lint, vitest, build, check
