---
status: accepted
date: 2026-11-29
decision-makers: maintainer
---

# Sign in with TOTP as the second factor, and re-authenticate before the actions that take over an account or the installation

Decided by the maintainer on 2026-11-29; the design was delegated and is recorded here.

## Context and Problem Statement

Epiak signs people in with a password only (spec 001). Spec 082 made the password harder to steal
and guess: no default password, an atomic throttle, device cookies, API tokens kept off every
account route. What is left is the stolen or reused password, and the stolen session: one cookie
is enough to create an administrator, mint a token, download the database with every sealed secret
and its key, or install a plugin. A rival monitoring tool has two-factor sign-in, a session list
and re-authentication; its re-authentication counter is reset by a correct password, which allows
unlimited code guessing with a stolen session (audit, `rivals/reports/security.md` §1.3, I-1).

The maintainer decided to build two-factor sign-in, a session list and re-authentication before
the repository goes public, and delegated the design. This ADR settles: which second factor; how
it is stored and enforced; what the half-signed-in state is; what re-authentication protects and
how its attempts are counted; how a lost factor is recovered; and what an upgrade changes.

## Decision Drivers

* Principle VI: secrets sealed at rest and never in answers, logs or exports; secure by default for
  new installations.
* ADR-0002 and the dependency rule: standard library first, `CGO_ENABLED=0`, nothing that calls out.
* ADR-0011: no measurable cost on the small profile; a sign-in already holds an Argon2 slot.
* No upgrade may lock anyone out, and the last administrator must be able to recover with access to
  the machine alone.
* Tokens, panels and status pages keep working as they do (scripts, televisions, the public page).
* A rule that can be enforced once, in the API's middleware, and enumerated by a test.

## Considered Options

* **A. TOTP (RFC 6238) with single-use recovery codes, a pending sign-in token, and a
  re-authentication window per session** (chosen).
* **B. WebAuthn and passkeys now.**
* **C. One-time codes sent by e-mail or Telegram.**
* **D. Delegate sign-in to an identity provider (OIDC).**

## Decision Outcome

Chosen option: **A**, because it works with any authenticator app, offline, on every installation
Epiak supports (a bare address on a LAN included), needs only HMAC-SHA1 from the standard library,
and its enforcement is a few columns and one middleware.

### The factor and how it is stored

- TOTP: HMAC-SHA1, 30-second steps, 6 digits, a 20-byte random secret; the previous and next steps
  are accepted for clock drift, every candidate compared in constant time.
- The secret is **sealed with `internal/secrets`** (associated data `users/<id>/totp`), like every
  other secret. It leaves the server once, in the answer of the set-up call, as an `otpauth://` link
  that the UI draws as a QR code with its own encoder (nothing is fetched from another host).
- **Replay**: the last accepted step is kept per user and only a later one passes, in one
  `UPDATE … WHERE totp_last_step < ?`. A code seen once is useless.
- **Recovery codes**: 10 random codes of 80 bits, shown once, stored as **SHA-256** of the user id
  and the code, used once. Not Argon2: with 80 random bits, offline guessing is out of reach
  whatever the hash, as for API tokens and session ids; a slow hash would only make each attempt
  cost up to ten Argon2 runs, which the throttle exists to avoid. Not keyed: a key would sit next
  to the database in `secret.key` and protect nothing the 80 bits do not.

### The sign-in

- Password first, unchanged (spec 082's throttle). For an account with two-factor a correct
  password opens **no session**: it returns a **pending token**, 32 random bytes stored hashed,
  valid 5 minutes, used once, 5 code attempts, accepted only by the second step, and bound to the
  device cookie the password step saw. The server records everything about it; the client can
  change nothing.
- The second step is counted **before** the code is checked, on `second:<user>` or, for a browser
  whose device cookie is valid for this user, `second-device:<hash>` (so someone else's guesses
  cannot lock the owner's browser out). **Only a correct code clears it, never a correct
  password.** The device cookie is renewed only when the sign-in completes.
- The answer to a correct password does say that a code is needed. Hiding it would mean asking
  every wrong password, and every account without two-factor, for a code that cannot work: not
  practical. What does not differ is the time taken and the password's throttling.
- "Remember this device" is **not built**: it would turn a cookie into the second factor.

### Re-authentication

- A **window of 10 minutes per session**, opened by a sign-in and by `POST /auth/reauth`
  (password, and a code when the account has two-factor). Its attempts count on `reauth:<user>`,
  cleared only when everything passed: the rival's flaw cannot happen.
- A route is marked `reauth` in its access rule; the middleware refuses a session outside its
  window with `403 reauth_required`, and the UI asks and repeats the request. The marked routes are
  those that **take over an account or the installation**: passwords and roles, users, tokens,
  two-factor itself and its policy, backups (download, restore, password, off-site), configuration
  import, plugins, the AI provider, the TLS certificate, agent uninstall and bulk update. The list
  lives in `internal/api/testdata/routes.txt`, and a test proves each one refuses without the
  window. Every one of them is session-only (spec 082): a token never reaches them.

### Policy and upgrade

- An installation setting: **off**, **administrators**, **everyone**. New databases start at
  *administrators*; existing ones keep *off* and show the administrator a prompt. It is outside the
  generic settings patch (which a token reaches) and outside the configuration export.
- A user who must have it and does not gets a session that reaches only the set-up (and sign-out
  and a first-start password change), computed at every request from the policy, so a change
  applies at once.
- `EPIAK_TWO_FACTOR` sets the policy when the first administrator is created and never after:
  scripted installs and test harnesses can start without the requirement, and nobody can lower it
  on an existing installation from the environment. `epiak demo` starts with it off.

### Recovery

- Recovery codes; an administrator resets another user's two-factor (with the window);
  `epiak reset-two-factor <user>` on the server, which needs shell access to the data directory.
  If `secret.key` is lost the secrets cannot be opened: recovery codes and the command still work.

### Consequences

* Good, because a stolen password alone no longer signs in to an account that has it, and a stolen
  session alone can no longer make itself permanent or take the installation.
* Good, because enforcement is one middleware rule enumerated by a test, and no dependency is added.
* Good, because nothing changes for an upgraded installation until an administrator decides.
* Bad, because TOTP does not stop real-time phishing; only a factor bound to the origin does.
* Bad, because the secrets travel in backups with the key that opens them, like every other secret
  (a backup and its password are the whole installation, as SECURITY.md must say).
* Bad, because every sensitive action more than 10 minutes after sign-in asks for the password
  again.

### Confirmation

`internal/auth` tests run RFC 6238's vectors, replay, the second-step and re-authentication
throttles (the rival's I-1 as a test), and the pending token's limits; `internal/api`'s route test
proves every `reauth` route refuses a session outside its window and is session-only; Playwright
covers set-up, the two-step sign-in, a session ended elsewhere and the dialog repeating an action.

## Pros and Cons of the Options

### B. WebAuthn and passkeys now

* Good, because it resists phishing: the browser binds the answer to the origin.
* Bad, because browsers allow it only on a secure context with a stable origin: a fresh Epiak is
  reached at `https://<address>:8443` with a self-signed certificate, where most browsers refuse or
  degrade WebAuthn, and the relying-party id is a name many installations do not have.
* Bad, because a correct server needs CBOR and COSE parsing, attestation choices and per-browser
  testing: a dependency or a large amount of security code, for a project at v0.0.x.
* Later, as a second kind of factor next to TOTP, once installations commonly have a name and a
  trusted certificate (spec 082's TLS work points there). The policy and the re-authentication
  window here do not change when it comes.

### C. Codes by e-mail or Telegram

* Good, because nothing to install.
* Bad, because they depend on a channel that may be down exactly when an administrator needs in,
  and Epiak's channels are configured by the same administrators: a compromised Epiak could point
  them elsewhere. Codes sent to a chat are readable by everyone in it.
* Bad, because Epiak users have no e-mail address today, and no notification is sent to a user's
  own channels yet.

### D. OIDC (an identity provider)

* Good, for organisations that have one: their own second factor, their offboarding.
* Bad, because a homelab or a small team often has none, and Epiak must be secure without one.
* Later, as an alternative sign-in, outside this decision; it would not remove TOTP for local
  accounts.

## More Information

- Spec 089 (`specs/089-two-factor-and-sessions/spec.md`) and its contract.
- Spec 082 for the session-only routes, the throttle and the device cookies this builds on.
- RFC 6238 (TOTP), RFC 4226 (HOTP).
