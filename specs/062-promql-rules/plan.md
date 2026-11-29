# Implementation Plan: Alert Rules Written in PromQL

**Branch**: `promql-rules` | **Date**: 2026-11-15 | **Spec**: [spec.md](spec.md)

## Summary

A `alert_rules` table (migration `0029`) and a `Rule` store in `internal/thresholds/rules.go`. The
evaluator's `Once` lists the rules next to the thresholds, turns each enabled one into a `Threshold`
carrying a private marker, and the existing loop evaluates it: no second evaluator. The marker
changes four things only: key prefix (`threshold:r<id>/`), no overrides or package gating, "present
means crossed, absent means recovered", and the reason/name wording. API under `/alert-rules`;
configio gains `rules`; the Thresholds screen gets an Advanced section.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | CRUD + check under `/alert-rules`; the screen uses them |
| V. Simple outside | The section is last on the Thresholds screen, collapsed until used |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Texts in English and Brazilian Portuguese; guide in both |

## Decisions

- Same table vs own table: own table; a rule has no package, value or defaults, and sharing ids
  with `thresholds` would make overrides ambiguous.
- Keys `threshold:r<id>/...` keep `incident.SelfAppearing` (resume after restart, persistence) and
  the notification kind unchanged.
- Query limits are the engine's (ADR-0010); validation runs `Vector` so the limits apply.

## Files

`internal/db/migrations/0029_promql_rules.sql`, `internal/thresholds/rules.go`, `thresholds.go`
(small), `internal/api/rules.go`, `api.go`, `internal/configio/*`, `internal/insights/objects.go`,
`cmd/epiak/main.go`, `web/app/src/routes/settings/Thresholds.tsx` + `Rules.tsx`, `screens.json`,
`locales/*.json`, UI catalog, `docs/guide/` (+ pt-BR), `docs/backlog.md`.
