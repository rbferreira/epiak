# Tasks: Presence History and Latency (spec 048)

- [x] T001 Spec, plan and tasks (this folder); first commit.
- [x] T002 `web/app/src/charts/presence.ts`: queries, hour window, hour states, return rule, summary.
- [x] T003 `web/app/src/charts/presence.test.ts`: table tests for T002.
- [x] T004 Catalog keys `presence.*` in `en.json` and `pt-BR.json` (parity test passes).
- [x] T005 `web/app/src/routes/HostPresence.tsx` and `HostPresence.module.css`: strip, summary, two charts.
- [x] T006 `web/app/src/routes/Host.tsx`: `hasPing` and the one line that renders the section.
- [x] T007 Guide: host page section in `docs/guide/` and `docs/guide/pt-BR/`.
- [x] T008 `docs/backlog.md`: move #129 to Done ("spec 048", 2026-11-15).
- [x] T009 Lab: lint, vitest, build, check (no Go file changed, so no `go` run).
- [x] T010 `git diff --stat main...HEAD` confirms only these files.
