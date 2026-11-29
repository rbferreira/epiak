# Tasks: Alert Rules Written in PromQL

**Input**: [spec.md](spec.md), [plan.md](plan.md)

- [x] T001 Migration `0029_promql_rules.sql`; `Rule` store (CRUD, validation of fields); tests
- [x] T002 Evaluator: rules through the existing loop; tests (open, hold on host, recover, failed query, disable)
- [x] T003 API `/alert-rules` (+ check), audit, contract; tests
- [x] T004 configio round trip; tests
- [x] T005 insights objects: rule keys are known objects
- [x] T006 Wire in `cmd/epiak`
- [x] T007 UI: Advanced section, form with check, list; screens.json; catalogs en and pt-BR
- [x] T008 Server catalog (reason, errors) en and pt-BR
- [x] T009 Guide en and pt-BR; backlog
- [x] T010 Lint, targeted tests, full `go test ./...`
