# Tasks: PromQL Written From a Plain-Language Question

**Input**: [spec.md](spec.md), [plan.md](plan.md)

- [x] T001 Migration `0037_promql_assist.sql`: rebuild `ai_features` with `promql_assist`; `promql_ratings`
- [x] T002 `internal/ai`: feature constant, instructions, catalog, user message, parse and run; tests (fake model)
- [x] T003 `internal/ai`: proposals in memory (one hour), rating store and hit-rate counts; tests
- [x] T004 API `/ai/promql/preview`, `/ai/promql`, `/ai/promql/rating`; audit; contract; tests
- [x] T005 Insights: `promql` hit rate in the report; tests
- [x] T006 Server catalog (refusals, failures) en and pt-BR
- [x] T007 UI: API client, box on Explore (review, send, use, edit, discard, rate); catalogs en and pt-BR; `screens.json`
- [x] T008 Settings › AI: the feature's row and explanation (en and pt-BR)
- [x] T009 Guide en and pt-BR; `docs/backlog.md` (Done, open index)
- [x] T010 Lint and targeted lab tests; `git diff --stat main...HEAD` check
