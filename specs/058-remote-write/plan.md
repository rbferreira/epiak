# Implementation Plan: Remote-Write Ingestion from Prometheus

**Branch**: `remote-write` | **Date**: 2026-11-15 | **Spec**: [spec.md](spec.md)

## Summary

`store.IngestRemoteWrite` already decodes and appends a remote-write request. It is generalised
into `IngestRemoteWriteWith(ctx, body, Options)`: a per-series admission function (the cap), the
identity labels, and labels to move aside; the old function becomes a wrapper with the same
behaviour. A new package `internal/remotewrite` holds the receiver: per-source active-series
tracker (last seen per series hash, pruned at 10 minutes), counters and a one-minute rate. The API
adds the handler `POST /write` (404 when off, token + scope + role checks, protocol checks) and
`GET /remote-write` for the screen; two Settings fields (migration `0028`) carry the switch and
the cap. The UI gets a Settings page.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Single binary | No new dependency; snappy and `prompb` are already in `go.mod` |
| III. API first | The screen uses `PATCH /settings` and `GET /remote-write` |
| ADR-0004 | Only `internal/store` touches the TSDB; the receiver sees an interface |
| ADR-0011 | A per-source cap, in memory, O(cap) with pruning at most every 30 s |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Texts in English and Brazilian Portuguese; guide in both |

## Decisions

- **Cap in memory, not by scanning the TSDB**: cheap and exact for what this source sent since
  start; after a restart a source may briefly re-send its series (they are admitted again).
- **Admission before append**, in the store's loop, so refused series cost no appender work.
- **Wrapper, not a signature change**, so `agentsrv` and its tests are untouched.

## Files

`internal/store/remotewrite.go` (+ test), `internal/remotewrite/` (new), `internal/api/remotewrite.go`
(+ test), `internal/api/settings.go`, `internal/settings/settings.go` (+ test),
`internal/configio/configio.go` (+ test), `internal/db/migrations/0028_remote_write.sql`,
`cmd/epiak/main.go`, `web/app/src/routes/settings/RemoteWrite.tsx` and its registration,
`locales/*.json`, `web/app/src/locales/*.json`, `docs/guide/` (+ `pt-BR/`), `docs/backlog.md`.
