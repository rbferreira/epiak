# Tasks: More Notification Channels

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Storage and validation (#71)

- [x] T001 Migration 0020: `kind` accepts the four kinds; deliveries and incident messages kept
  (`internal/db/more_channels_test.go`)
- [x] T002 Fields and validation per kind; optional secrets removable; `user:pass@` and auth over
  `none` refused (FR-001 to FR-003)
- [x] T003 Export and import of the non-secret fields; secrets as placeholders (FR-002, FR-005)

## Phase 2: Senders (US1 to US3)

- [x] T004 Email over `net/smtp`: STARTTLS, TLS, none; plain text and HTML; thread headers
- [x] T005 ntfy with priority from the severity and an optional token
- [x] T006 Discord embeds with colour, the opening message edited; Slack one message per event
- [x] T007 Tests: a fake SMTP server checks the thread headers; httptest servers check the ntfy,
  Discord and Slack payloads (`internal/notify/more_channels_test.go`); secrets absent from API
  reads and exports (`internal/api/more_channels_test.go`, `internal/configio/more_channels_test.go`)

## Phase 3: Screens and guide (US4)

- [x] T008 `ChannelKinds.tsx`: the fields of each kind; used by `NewChannel.tsx` and `Channel.tsx`;
  templates editor for every kind but the webhook (FR-007)
- [x] T009 `SecretField` `removable`; Discord and Slack secrets replaced, not removed
- [x] T010 Texts in both UI catalogs; `ChannelKinds.test.ts`
- [x] T011 Guide (en, pt-BR), backlog Done row
