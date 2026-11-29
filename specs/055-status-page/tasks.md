# Tasks: Public Status Page

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Server

- [x] T001 Migration 0027 and `internal/statuspages` store: create, list, get, update, rotate, revoke, prune, lookup by secret
- [x] T002 Builder: state, 90-day strip, open incidents; cache; leak test
- [x] T003 Per-address limiter
- [x] T004 API: admin routes and public routes, audit, `contracts/rest-api.yaml`
- [x] T005 configio round-trip; wiring in `cmd/epiak/main.go`; prune with the other prunes

## Phase 2: UI

- [x] T006 Settings > Status pages screen (`screens.json`), catalogs en and pt-BR
- [x] T007 Public screen `/status/:slug` and `/status`; strip component; tests

## Phase 3: Docs and verify

- [x] T008 Guide in both languages; backlog moved to Done
- [x] T009 Lab: build, targeted tests, lint, UI lint/vitest/build/check
