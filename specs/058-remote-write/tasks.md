# Tasks: Remote-Write Ingestion from Prometheus

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Store and receiver

- [x] T001 `store`: `IngestRemoteWriteWith` with admission, moved labels, `Capped` and `Histograms` counts; old function a wrapper
- [x] T002 `internal/remotewrite`: tracker, counters, rate; tests (cap, expiry, per source)

## Phase 2: API and settings

- [x] T003 Migration `0028`, settings fields, validation, `PATCH /settings`, configio
- [x] T004 `POST /write` and `GET /remote-write`; contract; wiring in `main.go`
- [x] T005 API tests: round trip, cap, auth refusals, 404 when off, protocol refusals

## Phase 3: Screen and docs

- [x] T006 Settings > Remote write page, catalogs (`en`, `pt-BR`)
- [x] T007 Guide in both languages; `docs/backlog.md`
- [x] T008 Lint, vitest, build, check, `go test ./...` on the lab
