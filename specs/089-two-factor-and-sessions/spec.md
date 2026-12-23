# Feature Specification: Two-factor sign-in, the session list and re-authentication

**Feature Branch**: `twofa` (on top of `sec-fixes`, spec 082)

**Created**: 2026-11-29

**Status**: In progress

**Input**: The maintainer's decision of 2026-11-29 to have two-factor sign-in before the repository
goes public (a rival has it, Epiak has none), with the design input of the security audit
(`rivals/reports/security.md` §5(a), and §1.2–1.3 for the rival's model and its flaw I-1).

**Decisions this spec builds on**: the constitution's Principle VI (authentication from the first
start; secrets sealed at rest, never in answers, logs or exports), spec 001 (sessions, roles, the
forced password change), spec 004 (API tokens, panel sessions), spec 082 (session-only routes and
`testdata/routes.txt`, the atomic login throttle and the device cookie, trusted proxies, a password
change ending sessions). **ADR-0020** records the structural choices: TOTP as the one second factor,
how it is stored and enforced, the re-authentication window and what it protects.

## Threats

### Addressed

| # | Threat | Answer |
|---|---|---|
| T1 | A stolen or guessed password signs in. | An account with two-factor needs a code from the authenticator app, or a recovery code, after the password. |
| T2 | Guessing the six digits with the password known. | The second step counts on its own counter per user (per known browser for a browser that signed in before), counted before the code is checked; a correct password never resets it (the rival's I-1). Each pending sign-in accepts five codes, then the password is asked again. |
| T3 | A code seen over a shoulder or in a phishing proxy's log is used again. | A TOTP code is accepted once: the last accepted time step is kept per user and only a later one passes, in one atomic update. A recovery code is used once. |
| T4 | A stolen session cookie (malware, a shared machine left signed in) is used to make itself permanent or take the account: a new password, a token, two-factor turned off, an administrator created, the database downloaded. | Those actions need a re-authentication window: the password again and, with two-factor, a code. The window lasts 10 minutes and belongs to that session only. |
| T5 | Guessing codes through re-authentication with a stolen session and the password. | Re-authentication counts every attempt on its own counter per user, cleared only when password and code both pass. |
| T6 | An attacker keeps a session open after the owner noticed. | Each user sees their sessions (when, where from, which browser) and ends any of them, or all the others; an administrator ends anyone's. Ending one takes effect at the next request; an open event stream notices within a minute. Turning two-factor on or off, a reset and a password change end the user's other sessions. |
| T7 | The half-signed-in state is abused: a pending sign-in used as a session, or its options changed by the client. | The pending token is a separate random value, stored hashed, valid 5 minutes, used once, accepted only by the second step, and bound to the device cookie the password step saw. Everything about it is decided by the server. |
| T8 | An upgrade locks people out, or a lost phone locks out the last administrator. | Existing installations keep the policy off; nothing changes until an administrator turns it on. Recovery codes; an administrator resets another user's two-factor; `epiak reset-two-factor` on the server resets anyone's, with shell access to the machine. |
| T9 | A token bypasses it. | Every route that manages accounts, tokens or two-factor is session-only (spec 082) and the sensitive ones also need the window, which a token never has. |

### Not addressed

- **Phishing in real time.** A proxy that relays the password and a fresh code at once signs in.
  Only a factor bound to the origin (WebAuthn) stops it; ADR-0020 says why it waits.
- **A compromised server or data directory.** The TOTP secrets are sealed with `secret.key`, which
  sits next to the database and travels in backups with it (as every other secret does). Whoever has
  the data directory, or a backup and its password, has the secrets.
- **Malware in the signed-in browser** can act inside a re-authentication window the person opens.
- **Panel sessions** (televisions, spec 004) and **public status pages** are outside sign-in by
  design: a panel reads only what its content shows. **API tokens** (and so the MCP server) never
  had a second factor: they are refused on every account route and every route that needs the
  window.
- Notifications of sign-ins to the user's channels; "remember this device" (left out, below).

## User stories

### US1: Turn on two-factor sign-in (P1)

In *My settings › Security*, a person without two-factor presses **Set up**. Epiak makes a secret
and shows it as a QR code drawn in the browser, as the `otpauth://` link and as text to type, with
the server's time (a phone more than a minute off fails). The person scans it, types a code, and
two-factor is on. Epiak then shows **10 recovery codes once**, to download or copy, and ends the
person's other sessions. Setting up does nothing until a code confirms it; leaving halfway leaves
two-factor off.

### US2: Sign in with a code (P1)

After the right password, a person with two-factor sees one field, "Code from your authenticator
app" (`autocomplete="one-time-code"`, digits, paste-friendly, 390 px wide), and a switch **Use a
recovery code**. A wrong code says so and lets them try again; after five, or after 5 minutes, the
sign-in starts over at the password. A recovery code works once; after using one the person reads
"7 recovery codes left" and is offered new ones.

### US3: Recovery codes (P1)

*My settings › Security* says how many recovery codes are left. **New recovery codes** (with the
window) makes ten new ones, shows them once and invalidates the old set. Every use is in the audit
log.

### US4: Re-authentication before sensitive actions (P1)

The actions below need a window opened by entering the password again and, with two-factor, a code.
A sign-in opens it. When the API answers `reauth_required`, a dialog asks for the password (and the
code), opens the window and repeats the original request; Cancel leaves it undone. The window lasts
10 minutes for that session.

| Action | Routes |
|---|---|
| Change a password | `POST /auth/password`; `PATCH /users/{id}` with `password` |
| Create a user or change a role | `POST /users`; `PATCH /users/{id}` with `role` |
| Disable, enable or remove a user (added after the review of 2026-11-29: a stolen session could lock the other administrators out) | `PATCH /users/{id}` with `disabled`; `DELETE /users/{id}` |
| Create an API token | `POST /tokens` |
| Link a Telegram account (a link made from a stolen session would outlive it; a disabled account or a two-factor reset removes the link; a new password keeps it and drops only a link still on its way, issue #825) | `POST /me/telegram/link` |
| Turn two-factor on or off, new recovery codes, reset another's | `POST /me/two-factor/enable`, `/disable`, `/recovery-codes`; `POST /users/{id}/two-factor/reset` |
| Change the two-factor policy | `PUT /settings/two-factor` |
| Download or restore a backup, change the backup password | `GET /backups/{id}/download`, `POST /restore`, `PUT /settings/backup-password` |
| Off-site storage | `PUT /settings/backup-offsite` |
| Import the configuration | `POST /config/import/apply` |
| Upload a plugin, approve its hosts | `POST /plugins`, `PATCH /plugins/{name}` |
| The AI provider | `PUT /ai/provider`, `DELETE /ai/provider` |
| The TLS certificate | `PUT /tls` |
| Uninstall an agent, update agents in bulk | `POST /hosts/{name}/agent/uninstall`, `POST /agents/update` |

Users have no e-mail address in Epiak; there is nothing else to protect there. Exporting the
configuration (secrets are placeholders) and a preview of an import (changes nothing) do not need
the window.

### US5: The policy (P1)

*Settings › Server › Two-factor sign-in*: **Off**, **Required for administrators**, **Required for
everyone**. A new installation starts at *Required for administrators*; an upgraded one keeps
*Off*. An administrator can require it only once their own account has it. A person who must have
it and does not is taken to the set-up right after the password and can do nothing else until it is
on (they may sign out, and change a first-start password first). Changing the policy needs the
window and is audited.

- An administrator without two-factor reads, on the Settings index and in *My settings › Security*,
  that their account signs in with a password only, with a link to set it up.
- **Unattended installs** (`EPIAK_ADMIN_PASSWORD`) start like any new installation: the first
  sign-in, in a browser, asks for the set-up. Nothing in the install runbooks signs in by script
  (the agent address is set with a token made in the browser), so they still work; they now say a
  phone with an authenticator app is needed at the first sign-in. A scripted install that must not
  ask sets `EPIAK_TWO_FACTOR=off` (or `everyone`), read **only when the database is created**: it
  cannot turn the requirement off on an existing installation. `epiak demo` starts with it off.

### US6: Losing the second factor (P2)

- With a recovery code: sign in with it, then turn two-factor off and on again, or make new codes.
- An administrator, in *Settings › Users*, **resets two-factor** of another user (with the window):
  their secret and recovery codes are deleted and their sessions end. If the policy requires it,
  they set it up again at their next sign-in.
- The last administrator, on the server: `epiak reset-two-factor <username>` (with the same
  `--data-dir`, as the user Epiak runs as) deletes that user's secret and recovery codes and ends
  their sessions; it needs shell access to the machine and is audited as the command line.

### US7: Sessions (P1)

*My settings › Security › Sessions*: each active session of the person: the browser and system in
plain words ("Firefox on Linux"), the address, when it started and when it was last used, and "This
session". **End** on each other one, and **End all other sessions**. *Settings › Users* shows each
user's two-factor state ("Two-factor", "Password only") and, from the row's menu, their sessions,
each of which an administrator may end, or all of them.

## Requirements

- **FR-001** TOTP per RFC 6238: HMAC-SHA1, 30-second steps, 6 digits, a secret of 20 random bytes
  (base32), the steps before and after the current one accepted, every candidate compared in
  constant time. Standard library only.
- **FR-002** The secret is sealed with `internal/secrets` (associated data `users/<id>/totp`) and is
  returned only by the set-up call that creates it. Set-up is refused while two-factor is on.
- **FR-003** A code is accepted only for a step later than the last accepted one, recorded with
  `UPDATE … WHERE totp_last_step < ?`; replay inside the window fails.
- **FR-004** Recovery codes: 10, each 16 base32 characters (80 bits), shown as four groups; stored
  as SHA-256 of the user id and the normalized code; used once (`used_at` set in one update);
  regenerating deletes the old set. Input ignores case, spaces and dashes.
- **FR-005** `POST /auth/login` with the right password, for an account with two-factor, opens no
  session and returns `second_factor_required` with a pending token (32 random bytes, stored as
  SHA-256 in `login_pending` with the user, the client address, the user agent, the hash of the
  device cookie shown, 5 minutes, 5 attempts). The device cookie is renewed only when the sign-in
  completes.
- **FR-006** `POST /auth/login/second-factor` (public; JSON and same-site as the login) takes the
  pending token and a code or a recovery code. It is counted before any check on
  `second:<user id>`, or `second-device:<hash>` when the pending sign-in carried a valid device
  cookie of this user; that counter is cleared only by a correct code. A pending token used with
  another device cookie, expired, used up or unknown answers `401 sign_in_expired`; a wrong code
  `401 invalid_code`; a blocked counter `429 too_many_attempts`.
- **FR-007** Re-authentication (`POST /auth/reauth`, password and, with two-factor, a code or a
  recovery code) counts every attempt on `reauth:<user id>` before checking, clears it only when
  everything passed, and sets the session's `reauth_until` to now + 10 minutes. A sign-in sets it
  too. `GET /auth/reauth` says until when.
- **FR-008** `access.reauth` marks a route; `authorize` refuses a session outside its window with
  `403 reauth_required`. `PATCH /users/{id}` asks for it only when the body changes a password or a
  role. `testdata/routes.txt` writes `reauth` or `reauth-some` after the class; a contract test
  fails on any route whose marker differs from the code, on a `reauth` route that is not
  session-only, and proves each `reauth` route refuses a session outside its window.
- **FR-009** The policy is a column of `settings` (`off`, `admins`, `everyone`), outside the
  generic `PATCH /settings` (a token reaches that one) and outside the configuration export; it is
  read with `GET /settings/two-factor` and changed with `PUT /settings/two-factor` (administrator,
  session, window; `409 two_factor_enable_first` without two-factor on the caller's account).
  Migration 0045 sets `admins` only when no user exists yet. `EPIAK_TWO_FACTOR` sets it when the
  first administrator is created, and is ignored afterwards.
- **FR-010** A session whose user must have two-factor and does not reaches only `GET /me`,
  `POST /auth/logout`, `POST /auth/password`, `GET|POST /auth/reauth`, `GET /me/two-factor`,
  `POST /me/two-factor/setup`, `POST /me/two-factor/enable`; anything else answers
  `403 two_factor_setup_required`. This is computed at every request from the policy, the role and
  the account, so a policy change applies at once.
- **FR-015** `EPIAK_REAUTH_WINDOW` (`--reauth-window`) shortens the window, between 10 seconds and
  10 minutes; it can never lengthen it. Browser tests use it to see the dialog without waiting.
- **FR-011** Turning two-factor on or off rotates the caller's session (new cookie and CSRF token)
  and ends the user's other sessions; a reset by an administrator or the command line ends all of
  that user's sessions and forgets their known browsers (device cookies). New recovery codes change
  no session. Disabling is
  refused (`409 two_factor_required`) while the policy requires it of the user.
- **FR-012** Sessions gain `public_id` (random, the only identifier ever shown), `user_agent`
  (first 256 bytes), `reauth_until` and `second_factor` (`totp`, `recovery` or empty). Existing
  sessions get a public id in the migration and keep working.
- **FR-013** Audit: `login` (with `second_factor`), `login.failed` (reason `invalid_code`,
  `sign_in_expired`, `throttled` too), `two_factor.enable`, `two_factor.disable`, `two_factor.reset`
  (object: the user; actor: the administrator or the command line), `two_factor.recovery_used`
  (with `left`), `two_factor.recovery_codes`, `two_factor.policy`, `reauth`, `reauth.failed`,
  `session.end`, `session.end_others`. No entry holds a code, a secret or a token.
- **FR-014** Every new error code has a message in `locales/`; every new UI string is in both UI
  catalogs; every new write has a screen in `screens.json`; the QR code is drawn by the UI's own
  code, so the page loads nothing from another host, and its code loads with *My settings*, not
  with the first page.

## Success criteria (attacks that must fail)

- **SC-001** RFC 6238's SHA-1 test vectors give its codes (`TestTOTPVectors`).
- **SC-002** With the password right and the code wrong, no session cookie is set and `GET /me`
  answers 401; with the code right, it answers the user (`TestSecondStep`, `TestTwoFactorOverHTTP`).
- **SC-003** A code accepted once is refused the second time within its window, at sign-in and at
  re-authentication (`TestCodeReplayRefused`).
- **SC-004** Guessing codes: after a correct password, 5 wrong codes block the user's second-step
  counter; a new correct password does not unblock it; a pending token accepts 5 codes then answers
  `sign_in_expired` (`TestSecondStepThrottleNotResetByPassword`).
- **SC-005** Re-authentication: alternating a correct password with wrong codes reaches the block;
  the counter is cleared only by a full success (`TestReauthNotResetByPassword`, the rival's I-1).
- **SC-006** A pending token is not a session: `GET /me` and every other route with it as cookie or
  bearer answer 401; it is refused after 5 minutes, after use, and with another device cookie
  (`TestPendingIsNotASession`).
- **SC-007** Every `reauth` route answers `403 reauth_required` to a session outside its window, and
  works inside it; `PATCH /users/{id}` with a password or a role too (`TestReauthRoutes`).
- **SC-008** A user who must set up two-factor gets `403 two_factor_setup_required` on everything
  but the set-up routes (`TestEnrolmentStage`).
- **SC-009** A recovery code works once, the count drops, regeneration kills the old set
  (`TestRecoveryCodes`).
- **SC-010** A session ended from another session answers 401 on its next request; "end all other
  sessions" keeps only the caller's (`TestSessionsEnded`, `TestSessionsEndedOverHTTP`).
- **SC-011** An existing database upgraded keeps the policy off and its admin signs in with the
  password only; a new database requires it for administrators (`TestPolicyDefaults`).
- **SC-012** `epiak reset-two-factor` lets the last administrator sign in with the password again
  (`TestResetTwoFactorCommand`).
- **SC-013** No audit entry or answer other than set-up holds the secret, a code or a recovery code
  (`TestTwoFactorOverHTTP`; `TestRecoveryCodes` for the stored form).

## Behaviour an administrator will notice after upgrading

1. Nothing at sign-in: the policy stays off. The Settings index and *My settings* say the account
   signs in with a password only, with a link to set up two-factor.
2. Changing a password, creating users or tokens, downloading or restoring backups and the other
   actions of US4 ask for the password again when the sign-in is more than 10 minutes old.
3. *My settings › Security* lists the sessions; *Settings › Users* shows who has two-factor.
4. New installations, unattended ones included, ask the first administrator to set it up at the
   first sign-in.

## Left out

- **Remember this device for 30 days.** Skipping the code on a known browser turns the device
  cookie into a second factor that a stolen browser profile carries with it, and needs its own
  revocation list next to the sessions. The second step is one field and a paste; it is not worth
  the weaker guarantee now.
- WebAuthn and passkeys, codes by e-mail or Telegram, single sign-on (ADR-0020).

## Tasks

- [x] T001 Spec, `contracts/rest-api.yaml`, ADR-0020 and the index.
- [x] T002 Migration 0045; TOTP and its RFC vectors; recovery codes; sealing.
- [x] T003 The two-step sign-in, the pending token and its throttle; tests SC-002, 004, 006.
- [x] T004 Re-authentication: service, middleware, `routes.txt` markers and their contract test; tests SC-003, 005, 007.
- [x] T005 Policy, enrolment stage, `EPIAK_TWO_FACTOR`, demo; tests SC-008, 011.
- [x] T006 Sessions: list, end, end others, administrator views; tests SC-010.
- [x] T007 `epiak reset-two-factor`; administrator reset; tests SC-012.
- [x] T008 UI: QR encoder and tests, second step on the login, the set-up (in My settings and the
  required screen), recovery codes, sessions, the re-authentication dialog and retry in the API
  client, Users (two-factor state, reset, sessions), the policy on Server, the Settings index
  prompt; both locales; `screens.json`.
- [x] T009 Playwright: set-up, two-step sign-in, a session ended from another context,
  re-authentication repeating an action.
- [x] T010 Guides: accounts and security (EN, pt-BR), install guides and the AI runbook.
- [x] T011 Lab: targeted tests, gofmt, vet, golangci-lint, checkheaders, vitest, lint, check, build
  (bundle delta); the full `go test ./...` once.
