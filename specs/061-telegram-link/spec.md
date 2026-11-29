# Feature Specification: Link Telegram Accounts to Epiak Users

**Feature Branch**: `telegram-link`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #73. "I'm on it" in Telegram acknowledges an incident as whoever is in the
configured chat. A user links their Telegram account once, from their profile, and the
acknowledgement can then be limited to linked operators and administrators, with the audit log
naming the Epiak user.

**Decisions this spec builds on**: spec 002 (the "I'm on it" button and the long-polling bot,
research R9), spec 037 (the notification channels), spec 038 (the profile screen), ADR-0005 (the
dependency rules; the bot only ever talks out to Telegram). No new ADR: the link is a table, a
one-time token and a setting.

## User Scenarios & Testing

### User Story 1 - A user links a Telegram account from the profile (P1)

**Acceptance Scenarios**:

1. **Given** an enabled Telegram channel, **When** the user presses *Link Telegram* on their
   profile, **Then** Epiak shows a link `https://t.me/<bot>?start=<token>` and the time it expires
   (15 minutes).
2. **Given** that link, **When** the user opens it in Telegram and presses Start, **Then** the bot
   replies that the account is linked to the Epiak user, and the profile shows the linked
   Telegram name.
3. **Given** a link already used, expired, or replaced by a newer one, **When** it is opened,
   **Then** the bot says it has expired or was used, and nothing is linked.
4. **Given** a Telegram account already linked to another Epiak user, **When** a second user
   opens a link with it, **Then** the bot refuses, and nothing changes.
5. **Given** no enabled Telegram channel, **When** the user asks for a link, **Then** the answer is
   refused with `telegram_no_channel` and the profile says a channel is needed first.

### User Story 2 - Unlink from the profile (P1)

**Acceptance Scenarios**:

1. **Given** a linked account, **When** the user unlinks it, **Then** the Telegram account stops
   counting as that user, and it can be linked again later.

### User Story 3 - Only linked operators acknowledge, when the administrator says so (P1)

**Acceptance Scenarios**:

1. **Given** the setting `telegram_ack_linked_only` is off (the default), **When** anyone in a
   configured chat presses "I'm on it", **Then** it works as before, named `@name (Telegram)`.
2. **Given** the setting is on, **When** a linked operator or administrator presses it, **Then**
   the incident is acknowledged as their Epiak username and the audit log records
   `incident.acknowledge` for that name, source `telegram`.
3. **Given** the setting is on, **When** a Telegram account that is not linked presses it, **Then**
   nothing changes and the bot answers that the account is not linked to Epiak.
4. **Given** the setting is on, **When** a linked viewer, or a linked user who is disabled, presses
   it, **Then** nothing changes and the bot answers that the account may not acknowledge.
5. **Given** a configuration without the key, **Then** the setting stays off, as today.

## Requirements

- **FR-001**: A link token is random, single-use and expires 15 minutes after it is issued. Only
  its SHA-256 is stored. A new token for a user replaces the user's previous one.
- **FR-002**: `POST /me/telegram/link` issues a token and returns the deep link and its expiry. It
  needs an enabled Telegram channel and reads the bot's name with `getMe` (cached per token).
- **FR-003**: The bot's poller also receives `message` updates. A private `/start <token>` consumes
  the token and stores the Telegram user id for the Epiak user. Other chats and other texts are
  ignored; a `/start` without a valid token gets the instructions.
- **FR-004**: One Telegram account links to one Epiak user at a time. A user has at most one linked
  account; linking again replaces it.
- **FR-005**: `GET /me/telegram` says whether the user is linked (name, time) and whether an
  enabled Telegram channel exists; it makes no call to Telegram. `DELETE /me/telegram` unlinks.
- **FR-006**: `telegram_ack_linked_only` (boolean, default false) is read and written through
  `GET`/`PATCH /settings`, exported and imported by configuration files (absent key: unchanged),
  and editable in *Settings > Server* in both languages.
- **FR-007**: With the setting on, "I'm on it" from a Telegram account acts only for a linked user
  whose account is enabled and whose role is operator or administrator; the acknowledgement is
  named with the Epiak username. With the setting off, nothing differs from today.
- **FR-008**: Linking, and the acknowledgement that uses it, are audited with the Epiak username.
- **FR-009**: Every message the bot sends is in the linked user's language (English before a link).

## Assumptions

Made without the maintainer, who cannot answer questions.

- **The token is stored as a hash.** The link is shown once; a database copy does not hold a usable
  token.
- **One bot named.** The link names the bot of the first enabled Telegram channel (lowest id). A
  token is not bound to a bot: a `/start` received by any of Epiak's bots consumes it.
- **Linking is not an approval of Telegram's identity beyond the token.** The user opens the link
  in their own Telegram; the id that sends `/start` with the token is the one stored.
- **The setting covers acknowledgement only.** Notifications still go to every configured chat.
- **A link does not expire.** Only the token does. Unlinking is the user's own action; an
  administrator removing a user deletes the link with the user.
- **Audit of the acknowledgement.** The existing Telegram path records it with the system actor
  kind and the Epiak username as the actor name (`source: telegram`), so no change to the
  acknowledgement callback is needed.
- **Linked viewers are refused only when the setting is on.** Default behaviour keeps every user
  in a configured chat able to acknowledge, as the issue asks.
- **No configuration export of the links themselves.** They belong to a user account, not to the
  configuration; the setting is exported.
- **The bot's name is read once per token and kept in memory.** Opening the profile makes no call
  to Telegram; only asking for a link does.
- **Replies are in English until the account is known.** A `/start` with an expired or taken token
  has no Epiak user yet, so the bot answers in English; a linked reply uses the user's language.
