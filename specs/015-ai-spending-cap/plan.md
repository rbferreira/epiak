# Implementation Plan: AI Spending Cap

**Branch**: `015-ai-spending-cap` | **Date**: 2026-11-13 | **Spec**: [spec.md](spec.md)

## Summary

A one-row table for the cap, a use-for-the-month query over `ai_calls`, one check in the runner
before an automatic call, and one section on Settings › AI. Nothing new is recorded per call.

## Technical Context

- **Storage** (ADR-0007): migration `0011_ai_cap.sql` (renumbered by the orchestrator at merge):
  table `ai_cap` (the cap, version, the month and level last announced) and
  `incident_causes.model_skipped`.
- **`internal/ai/cap.go`**: `MonthBounds`, `Store.Cap`, `SetCap`/`SetCapTx`, `CapCrossed` (one write
  transaction reads use and the announced level, so two workers announce a level once),
  `CapReachedNow`. `Store.Location` is the installation's zone (main wires `windows.Location`).
- **Runner** (`runner.go`): `run` skips an automatic job (`!job.person`) with `cap_reached` before
  `call`, and calls its `Failed`; after each call `announceCap` writes the audit entry. People's jobs
  (`Do`) are never checked. `Runner.Audit` is new, nil-safe.
- **Probable cause** (`features.go`, `cause`): the `Failed` of the cause's call stores
  `model_skipped`; the API shows it in `probable_cause`.
- **API** (`api/ai.go`): `GET`/`PUT /ai/cap`; contract in `contracts/rest-api.yaml`; `screens.json`.
- **Configuration**: `ai.monthly_token_cap` in `configio/ai.go`.
- **UI**: `Cap` section in Settings › AI, a sentence in `ProbableCause`, both catalogs.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | One row, one indexed SUM per automatic call; no new loop or process |
| III. API first | Route, screen and file all carry it |
| V. Simple outside | 0 by default: nobody sees a difference until they set it |
| VIII. Written first | This spec before the code |
| IX. Global | Catalogs and guide in English and Brazilian Portuguese |

## Decisions

- **Counted from `ai_calls`**, not a counter: one source of truth, correct across restarts and
  time-zone changes.
- **Checked at start, not mid-call**: simple, and over by at most the two calls in flight.
- **Notices through the audit log**: see the spec's Assumptions.
