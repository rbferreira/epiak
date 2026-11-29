# Implementation Plan: Security Limits

**Branch**: `sec-limits` | **Date**: 2026-11-14 | **Spec**: [spec.md](spec.md)

## Summary

Three limits, each at the place that already owns the thing it limits. The refused-enrollment audit
is rate-limited per source address in `agentsrv`, with the injected clock. The event stream cap is
counted per owner in the `api` handler of `GET /events`, before the hub is asked for a subscriber, and
given back by the handler's defer, so every way a stream ends frees its slot. The list default is
applied where the Prometheus-compatible API reads its limit, and a cut answer is reported through the
`warnings` the envelope already has.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| Do not break what exists | Refusal answers, stream answers below the cap and query answers are unchanged; the list default only acts on requests that had no limit |
| III. API first | No new route; one new error code on `/events` (contract updated in spec 004) |
| IX. Global | Texts in English and Brazilian Portuguese (`too_many_own_streams`); Prometheus warnings stay English, as its other messages |
| VIII. Written first | This spec, plan and tasks before the code |

## Decisions

- **Limit per source address, not per request.** The key is `RemoteAddr` without its port; the audit
  entry keeps `RemoteAddr` as before. Memory is bounded by pruning on each use: a map holds only the
  sources of the last minute.
- **Owner of a stream**: `token:<id>` for an API token, `panel:<id>` for a panel access, `user:<id>`
  otherwise. Counted in `API`, not in the event hub, because the hub knows panels but not users or
  tokens.
- **Probe one more than the limit** from the engine, so an answer of exactly the limit is not reported
  as cut. The engine's own truncation is unchanged.
- **The envelope**: a list answer carries its warnings through the result without becoming a query
  answer; `epiak.resolutions` is still only for query answers.

## Files

`internal/agentsrv/enroll.go` (+ `enroll_test.go`, `agentsrv_test.go`), `internal/api/live.go`
(+ `live_test.go`, `api.go`), `internal/promapi/promapi.go` (+ `limits_test.go`), `locales/*.json`,
`specs/004-web-ui/contracts/rest-api.yaml`, `specs/001-foundation-storage/contracts/prometheus-api.md`,
`docs/guide/` (`ui`, `collecting`, `agent`) and `docs/backlog.md`.
