# Tasks: Faster Screens on Small Machines

**Input**: [spec.md](spec.md), [plan.md](plan.md)

- [x] T001 Baseline on the lab (one core): `bench/run/screens.py` and `bench/run/run.sh small`, several runs
- [x] T002 `List`: rank over the index, filter by id, capped total; tests (order, filters, cap, paging)
- [x] T003 API: `total_capped`; contract; UI "1,000+"; catalogs en and pt-BR
- [x] T004 `bySubjects` ids first; `listChecks` one host; query-count regression test
- [x] T005 After numbers, same way; table in the spec
- [x] T006 Guide en and pt-BR, backlog; lint, targeted tests, full `go test` once
