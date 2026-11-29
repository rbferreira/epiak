# Feature Specification: More Notification Channels

**Feature Branch**: `notify-channels`

**Created**: 2026-11-14

**Status**: Implemented

**Input**: GitHub issue #71. Epiak tells people through Telegram and a signed webhook. Most homelabs
already live in email, ntfy, Discord or Slack, and today reaching them needs a webhook relay.

**Decisions this spec builds on**: ADR-0005 (notifications: Telegram first, a thread per incident),
spec 002 (channels, deliveries, templates, retries, the channel-failure incident), spec 006
(every write has a screen; secrets never shown back), spec 034 (no credentials in stored URLs).
No new ADR: four more kinds of an existing concept.

## User Stories

### User Story 1 - Email (P1)

An administrator adds an email channel: SMTP server, security (STARTTLS, TLS or none), port,
optional user name and password, from, and up to 20 recipients. Each event is one message in
plain text and simple HTML, and an incident's messages are threaded (`Message-ID`,
`In-Reply-To`, `References`) so a mail program shows one conversation.

### User Story 2 - ntfy (P1)

An ntfy channel names a server (empty: `https://ntfy.sh`), a topic and an optional access token.
The push priority follows the severity (Critical 5, High 4, Medium 3, Info 2; acknowledged or
merged 2, resolved 3).

### User Story 3 - Discord and Slack (P1)

A Discord or Slack channel is a webhook address, which is a credential and kept as the channel's
secret. Discord posts an embed with the severity's colour and edits the opening message as the
incident changes (as Telegram does); Slack posts one message per event.

### User Story 4 - The same screens (P1)

The four kinds are added from **Add channel** and edited on the channel's page, with **Send a
test**, the message templates and their preview, in both languages.

## Requirements

- **FR-001** `kind` accepts `email`, `ntfy`, `discord` and `slack` on `POST /channels`; their fields
  are `host`, `port`, `security`, `username`, `from`, `to` (email), `url`, `topic` (ntfy), and
  `secret` (the password, the token, the webhook address). Validation errors name the field.
- **FR-002** Secrets are encrypted at rest as the others, never returned (`has_secret` only), and
  exported as a placeholder. Email and ntfy secrets are optional and can be removed (`"secret": ""`);
  Discord and Slack require one.
- **FR-003** Outbound addresses go through the webhook's URL validation; an address with
  `user:pass@` is refused. A user name and password over `security: none` is refused.
- **FR-004** The senders use the channel's templates and language, the delivery queue, retries and
  the channel-failure incident of spec 002.
- **FR-005** Configuration export and import round-trip the non-secret fields.
- **FR-006** No new Go dependency: `net/smtp`, `net/mail` and `net/http`.
- **FR-007** The new-channel and channel screens offer the four kinds, each with its own fields; the
  guide describes each with an example on reserved names.

## Assumptions

- **Email: one message per event, threaded by headers.** The opening message's `Message-ID` is
  derived from the incident, so the others refer to it without storing anything new.
- **Discord edits, Slack does not.** A Slack incoming webhook cannot edit a message; a Slack app
  token would, but that is a heavier setup than this issue asks for.
- **The `channels` table is rebuilt** (migration 0020) because SQLite cannot change a CHECK
  constraint; its two dependants (deliveries, incident messages) are copied aside and restored with
  the same rows and index.
- **20 recipients at most** per email channel: enough for a team, small enough that one failing
  address is found.
