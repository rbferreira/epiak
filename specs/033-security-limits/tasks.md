# Tasks: Security Limits

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Refused enrollments audited once a minute (US1, #95)

- [x] T001 Limiter per source address with the injected clock; pruned on use (FR-001, FR-002)
- [x] T002 Tests: two refusals in a minute make one entry; two sources make two; a minute later a new one; bounded map; port dropped

## Phase 2: Streams per owner (US2, #97)

- [x] T003 Count per owner in the `/events` handler; release on every end (FR-003, FR-004)
- [x] T004 Locales `too_many_own_streams` (en, pt-BR); contract 004 answers 429
- [x] T005 Test: the ninth stream is 429 with the message; a closed stream frees its slot

## Phase 3: Bounded lists (US3, #98)

- [x] T006 Default 10,000 for list answers with no limit or 0; probe one more; warning when cut (FR-005, FR-006)
- [x] T007 Tests: default cut with warning; zero is the default; explicit limit honoured; exact fit has no warning; built-in default

## Phase 4: Docs and backlog

- [x] T008 Guide notes in English and Portuguese: `ui`, `collecting`, `agent`; Prometheus contract (spec 001)
- [x] T009 `docs/backlog.md`: three items in Done as spec 033, dropped from the follow-ups index
