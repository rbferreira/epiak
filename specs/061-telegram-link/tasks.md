# Tasks: Link Telegram Accounts to Epiak Users

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Storage and settings

- [x] T001 Migration `0030_telegram_link.sql`: `telegram_links`, `telegram_link_tokens`, `settings.telegram_ack_linked_only`
- [x] T002 Settings field, get/update SQL, PATCH field, configio export/import (FR-006)

## Phase 2: Linking (US1, US2)

- [x] T003 `internal/notify/telegram_link.go`: issue, consume (single-use, expiry, taken), lookup, unlink, bot name (FR-001..FR-005)
- [x] T004 `poll.go`: `message` updates, `/start` handling in private chats, replies in the user's language (FR-003, FR-009)
- [x] T005 Tests: fake Bot API with `getMe` and `/start`; expiry with the fake clock; replaced token; taken account; unlink and relink

## Phase 3: Linked-only acknowledgement (US3)

- [x] T006 `handlePress`: setting read; linked operator or admin acts under the Epiak name; viewer, disabled, unlinked refused (FR-007)
- [x] T007 Tests: default unchanged (existing tests stay green); each refusal. The audit line written by the hook in `main.go` is not unit-tested (it is the existing acknowledgement audit, unchanged)

## Phase 4: API and wiring

- [x] T008 `internal/api/telegram.go`: `GET`/`POST`/`DELETE` `/me/telegram`, `telegram_no_channel` (FR-002, FR-005)
- [x] T009 `contracts/rest-api.yaml`, `screens.json`, audit records, `cmd/epiak/main.go` wiring
- [x] T010 API tests (own profile only; no channel; unlink; the setting)

## Phase 5: Screens and text

- [x] T011 Profile section "Telegram" in `MySettings.tsx` (link, open link, expiry, unlink)
- [x] T012 Server toggle `telegram_ack_linked_only` in `Server.tsx` with hint
- [x] T013 Catalogs in `locales/*.json` and `web/app/src/locales/*.json` (parity)
- [x] T014 Unit tests for the profile logic (`telegram-link.test.ts`); `npm run lint`, `vitest`, `build`, `check` on the lab

## Phase 6: Docs

- [x] T015 `docs/guide/` and `pt-BR/`: link Telegram, the setting; `docs/backlog.md` moved to Done
