# Tasks: The Time Epiak Itself Was Away

## User Story 1 - Epiak remembers when it was away

- [x] T001 Migration 0057: `absences`, `absence_lookback`; `absences` in `db.HistoryTables`; db test
- [x] T002 `internal/absence`: `FromStart`, `Record`, `List`, tests (clean, unclean, first start)
- [x] T003 `Gaps` and `LookBack`, tests over a prepared series (gaps, under 2 min, once)
- [x] T004 `cmd/epiak/main.go`: record at start, look back in the background

## User Story 2 - A report says what was not measured

- [x] T005 `sla`: `away_s` from the check's creation, `absences` newest first, at most 100; tests
- [x] T006 Contract (`rest-api.yaml`)

## User Story 3 - Epiak's own machine

- [x] T007 `identity.MachineID`, `inventory.OwnHost`; tests (none without an agent on the machine)
- [x] T008 `sla`: own host's unclean absences as down and outages; API wiring; host's fact

## User Story 4 - The SLA screen

- [x] T009 `availability-data.ts`: folds, totals, CSV; vitest
- [x] T010 `Availability.tsx`: row mark and detail, second fold, head line, print; locales
- [x] T011 Browser test; docs and changelog

## User Story 5 - The same truth elsewhere

- [x] T012 Health report availability says time not measured once
