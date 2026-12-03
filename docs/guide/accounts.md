# Accounts and sign-in security

Who signs in to Epiak, how, and what protects an account when a password or a session is stolen.
The decision behind it is [ADR-0020](../decisions/0020-require-a-second-factor-with-totp-and-re-authentication.md).

## Roles

Three roles, set under **Settings → Users**: *viewers* look; *operators* also take incidents and
put things in maintenance; *administrators* change everything. API tokens act as their owner,
never beyond the owner's role (*Settings → API tokens*).

## Two-factor sign-in

After the password, a six-digit code from an authenticator app on a phone (any app that reads
TOTP: Aegis, 2FAS, Google Authenticator, 1Password, Bitwarden and others). A stolen or reused
password alone no longer signs in.

**Set it up** in **My settings → Security → Set up two-factor**:

1. Scan the QR code with the app, or type the secret shown under it (on the phone itself, *open it
   in the app*). The QR code is drawn by the page; nothing is sent to another site. The screen
   shows the server's time: if the phone's clock is more than a minute off, codes fail.
2. Type the code the app shows and press **Turn on**.
3. Save the **10 recovery codes**, shown once (download or copy). Keep them somewhere other than
   the phone. Each one signs in once without the app.

Turning it on ends your other sessions. Until a code confirms it, nothing changes.

**Signing in**: the password, then the code (one field; a paste with spaces works). **Use a
recovery code** switches the field. After five wrong codes, or five minutes, the sign-in starts
again at the password. A code works once: the same six digits are refused a second time.

**Waiting after wrong tries.** The password and the code are counted apart. After five wrong
passwords Epiak makes you wait, a little longer each time (up to 15 minutes); the right password
clears the password's count. Wrong codes have a count of their own, which only a complete sign-in
(the right code) clears: typing the right password again does not. Otherwise someone who knows the
password could try four codes, type the password again to start over, and repeat for ever. A
browser that signed in to your account before keeps counts of its own, so someone else's tries do
not make you wait.

**Recovery codes**: *My settings → Security* says how many are left; **New recovery codes** makes
ten new ones and the old set stops working. After a sign-in with a recovery code, Epiak says how
many are left and offers new ones.

**Turning it off** is in the same place. When the installation requires it of you, the **Turn off**
row stays, its button disabled, with the reason: who requires it and, for an administrator, a link
to change that (below). An administrator who signs in with a password only sees a standing
warning, in My settings and on the Settings page: the password alone opens everything. It goes
away only when two-factor is turned on.

## Who must have it: the policy

**Settings → Server → Two-factor sign-in**: *Nobody*, *Administrators* or *Everyone*.

- A **new installation** starts at *Administrators*: the first administrator sets it up at the
  first sign-in, right after the password (and after the one-time password is changed). Until it is
  on, that session reaches nothing else; *Log out* is offered.
- An **upgraded installation** keeps *Nobody*: nothing changes at sign-in. The Settings page tells
  an administrator who signs in with a password only, with a link to set it up.
- To turn your own off as an administrator under *Administrators*, choose *Nobody* here first,
  save, and then turn it off in *My settings*. Saving the policy turns nobody's off by itself.
- To require it, your own account must have it first. A change applies at once: someone required
  who has not set it up is sent to the set-up at their next request.
- Panels (televisions) and public status pages are outside sign-in. API tokens, and so the MCP
  server, have no second factor; they are refused on every account route and on every action of
  the list below.

A scripted install that must not ask can start with `EPIAK_TWO_FACTOR=off` (or `everyone`). It is
read only when the database is created: on an installation that already has users, the variable
changes nothing, so nobody can lower the requirement from the environment.

## Confirming it is you before sensitive actions

Some changes ask for the password again (and a code, with two-factor) when your sign-in is more
than 10 minutes old. A dialog asks, then the change goes on; *Cancel* leaves it undone. The window
then lasts 10 minutes for that session.

- changing a password (yours or someone else's), creating a user, changing a role, disabling,
  enabling or removing a user;
- creating an API token;
- turning two-factor on or off, new recovery codes, resetting someone's two-factor, the policy;
- downloading or restoring a backup, the backup password, the off-site copy;
- importing the configuration;
- uploading a plugin or changing the hosts it may reach;
- the AI provider, the TLS certificate;
- uninstalling an agent, updating agents in bulk.

Each try counts: after a few wrong ones, Epiak makes you wait, and a right password with a wrong
code counts as wrong. `EPIAK_REAUTH_WINDOW` (for example `5m`) makes the window shorter; it cannot
make it longer than 10 minutes.

## Sessions

**My settings → Sessions** lists where your account is signed in: the browser and system, the
address, when it started and when it was last used, and *This session*. **End** stops one at once
(an open live view notices within a minute); **End the other sessions** keeps only yours. An
administrator sees and ends anyone's from the row's menu in *Settings → Users*.

A password change, turning two-factor on or off, and a reset end the user's other sessions. A
session ends by itself after 12 hours without use, and after 7 days in any case.

## Losing the phone

- **With a recovery code**: sign in with it, then in *My settings → Security* turn two-factor off
  and on again with the new phone (or, when the installation requires it, ask an administrator to
  reset it).
- **Another administrator** resets it: *Settings → Users*, the user's menu, **Reset two-factor**.
  Their secret and recovery codes are deleted and their sessions end. If the policy requires it,
  they set it up again at their next sign-in.
- **The last administrator**, on the server, as the user Epiak runs as (it needs the data
  directory, so shell access to the machine):

  ```sh
  epiak reset-two-factor --data-dir /var/lib/epiak admin
  # Docker: docker compose exec epiak epiak reset-two-factor admin
  ```

  It removes that user's two-factor and ends their sessions, writes it in the audit log as the
  command line, and can run while Epiak runs.

## What is stored, and where

- Passwords: Argon2id hashes. Sessions, API tokens, pending sign-ins and device cookies: SHA-256 of
  random values. Recovery codes: SHA-256 of 80 random bits each.
- The two-factor secrets are sealed with `secret.key`, which sits next to the database and travels
  in backups with it, like every other secret: a backup and its password are the whole
  installation.
- Every sign-in, failed sign-in, two-factor change, use of a recovery code, re-authentication and
  ended session is in the audit log (*Settings → Audit log*). No entry holds a code or a secret.

## What it does not protect against

A site that imitates Epiak and relays your password and a fresh code at once (real-time phishing):
only a factor bound to the address, such as a passkey, stops that, and Epiak does not have one yet.
Malware in your signed-in browser can act within a window you open. Whoever controls the server or
its data directory controls the accounts.
