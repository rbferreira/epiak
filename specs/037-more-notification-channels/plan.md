# Implementation Plan: More Notification Channels

**Branch**: `notify-channels` | **Date**: 2026-11-14 | **Spec**: [spec.md](spec.md)

## Summary

Four kinds beside Telegram and webhook. The channel row keeps their non-secret fields in `params`
(JSON) and the credential in the encrypted `secret`; validation per kind; four senders on the same
delivery queue; the existing screens gain the fields.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | The existing `/channels` routes; new kinds and fields, no new route |
| V. Light | Standard library only (`net/smtp`, `net/mail`, `net/http`) |
| VI. Secure by default | Secrets encrypted, never returned, exported as placeholders; URL validation of webhooks |
| VII. Calm interface | One message per incident where the target allows (email thread, Discord edit) |
| IX. Global | Server and UI texts in en and pt-BR; guide in both languages |

## Decisions

- **Fields in `params`.** The row already stores per-kind fields as JSON (Telegram's chat id); the
  new ones join them. Migration 0020 only widens the `kind` CHECK.
- **The webhook address is the secret** for Discord and Slack: it is what authorises posting.
- **Threading by stored message ids** for Discord, as Telegram does (`incident_messages`); email
  derives the root `Message-ID` from the incident.
- **UI: one component for the four kinds** (`settings/ChannelKinds.tsx`), used by the new-channel
  form and the channel page; `SecretField` gets `removable` so a required secret is replaced, not
  removed.

## Files

- `internal/db/migrations/0020_more_channels.sql`
- `internal/notify/channels.go`, `channels_more.go` (validation), `senders.go`, `senders_more.go`,
  `queue.go`
- `internal/api/notifications.go`, `internal/configio/monitoring.go`
- `locales/*.json` (error codes, email subject, button)
- `web/app/src/routes/settings/ChannelKinds.tsx` (new), `Channel.tsx`, `Channels.tsx`,
  `web/app/src/routes/NewChannel.tsx`, `web/app/src/forms/SecretField.tsx`, UI catalogs
- `docs/guide/incidents.md`, `docs/guide/pt-BR/incidents.md`, `docs/backlog.md`
