# Implementation Plan: Recovery Confirmation

**Branch**: `014-recovery-confirmation` | **Date**: 2026-11-13 | **Spec**: [spec.md](spec.md)

## Summary

One optional number per check, `recover_s`, read by the incident engine: a passing result of an
object with a confirmed failure starts (or continues) a recovery window instead of closing at
once; a failure clears it; the end of the window, by a result or by the engine tick, runs the
existing recovery path.

## Technical Context

- **Storage**: migration `0010_recover_s.sql`, `checks.recover_s INTEGER NOT NULL DEFAULT 0`
  with a 0..3600 check.
- **inventory**: `Check.RecoverS`, validated beside `ConfirmS`; `Node.RecoverS` set for check
  nodes and for a host from its host check.
- **Engine** (`internal/incident/engine.go`): `objState` gains `recovering` and `passSince`.
  `Report` on a passing result holds the object as failing and confirmed while the window runs;
  the failing branch clears `recovering`; `Tick` ends elapsed windows; `releaseImpacts` skips
  recovering objects; the unstable-quiet check in `tickIncident` waits while the root is
  recovering. The window is memory-only: a restart with an open incident starts a full window at
  the first passing result (safe, at most one recovery time longer).
- **Timeline**: the `resolved` event detail carries `recovery_s`; the UI line reads "Resolved
  after N s of passing".
- **API**: `recover_s` in the check input and output; no new route, so `screens.json` is
  unchanged. **configio**: `recover_s`, omitted when 0. **UI**: `DurationField` in `CheckForm`.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | One integer, no new loop: the existing 5 s tick |
| III. API first | Settable through the API, the form and the file |
| V. Simple outside | 0 by default: nobody sees a difference until they ask |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Label, hint and timeline line in both catalogs; guide in both |

## Project Structure

```text
internal/db/migrations/0010_recover_s.sql
internal/inventory/{inventory,checks,nodes}.go    # field, validation, SQL, node
internal/incident/engine.go, engine_test.go       # the window and its tests
internal/api/monitoring.go                        # input/apply
internal/configio/monitoring.go                   # export and import
web/app/src/routes/{CheckForm,Incident}.tsx, locales/{en,pt-BR}.json
docs/guide/checks.md, docs/guide/pt-BR/checks.md, docs/backlog.md
```
