# Implementation Plan: Link Telegram Accounts to Epiak Users

**Branch**: `telegram-link` | **Date**: 2026-11-15 | **Spec**: [spec.md](spec.md)

## Summary

A link is a row in `telegram_links` (one per Epiak user, the Telegram id unique), created when the
bot receives `/start <token>` in a private chat, the token having been issued by
`POST /me/telegram/link` and stored as a hash in `telegram_link_tokens`. The bot poller, already
long-polling for `callback_query`, also asks for `message`. The "I'm on it" press checks the
setting `telegram_ack_linked_only` first: off, the code path is the one that exists; on, the
pressing Telegram account must map to an enabled operator or administrator, and the incident is
acknowledged under that Epiak username.

## Technical Context

- Notifications and the bot: `internal/notify` (`poll.go`, `senders.go`, `queue.go`). The new code
  lives in `internal/notify/telegram_link.go` and `poll.go` gains one branch.
- Settings: `internal/settings` (one boolean), `internal/configio` (export and import).
- REST: `internal/api/telegram.go` (three routes under `/me/telegram` and the setting through the
  existing `/settings`). `specs/061-telegram-link/contracts/rest-api.yaml`.
- Wiring: `cmd/epiak/main.go` sets the setting reader and the audit hook on the notifier.
- UI: `web/app/src/routes/MySettings.tsx` (a Telegram section), `routes/settings/Server.tsx` (one
  toggle), catalogs `en.json`/`pt-BR.json` in both `locales/` (server) and `web/app/src/locales/`.
- Migration: `0030_telegram_link.sql` (the number is the orchestrator's to confirm at merge).

## Constitution and conventions

- Surgical: the default (setting off) is today's behaviour, byte for byte in the acknowledgement.
- Tokens are never stored in clear; the link page shows it once.
- Writes to `/me/telegram` have a screen (`web/app/src/api/screens.json`).
- Fake clock for expiry; the Bot API is faked with `httptest` as the notify tests already do.

## Steps

1. Spec, plan, tasks, contract (this commit).
2. Migration, settings field, configio.
3. `telegram_link.go`: tokens, consume, link lookup, unlink, operator lookup, bot name; tests.
4. `poll.go`: `message` updates for `/start`; the linked-only gate in `handlePress`; tests with the
   fake Bot API.
5. API routes, contract, screens, audit; API tests.
6. Web: profile section, Server toggle, catalogs; unit tests; build and lint on the lab.
7. Docs (`docs/guide/` and `pt-BR/`), backlog move.
