# Feature Specification: Security before going public

**Feature Branch**: `sec-fixes`

**Created**: 2026-11-29

**Status**: In progress

**Input**: The adversarial security audit of 2026-11-29 (`rivals/reports/security.md`, findings
E1…E17), before the repository goes public. Blocking: E1–E6. Should: E7, E9–E13. Not in this run:
E8 (signed agent updates) and the agent unit's systemd hardening (a proposal closes this spec), and
two-factor sign-in, the session list and re-authentication (the next run, on top of this branch).

**Decisions this spec builds on**: the constitution's Principle VI (authentication from the first
start; secrets never in API answers, logs or exports), spec 001 (first start, the forced password
change, restore at the first start), spec 004 (API tokens, `sessionOnly`), spec 034 (secrets out of
answers), spec 046 (heartbeat), spec 061 (Telegram links). No ADR: no structural choice changes;
every fix narrows an existing behaviour.

Every finding was checked against the code before it was fixed. Where the audit was partly wrong, it
says so below.

## What is wrong today

- **E1 First-start claim.** A fresh install without `EPIAK_ADMIN_PASSWORD` creates `admin` with the
  password `admin` (`internal/auth/auth.go`). Whoever reaches it first logs in, sets a password and
  owns it; while the password must still be changed, `POST /restore` is open to that session, so a
  crafted backup can be restored too. Confirmed.
- **E2 Admin tokens.** Only `POST /tokens`, `/auth/password` and `/auth/logout` refuse API tokens. An
  administrator's read-write token can reset any password with `PATCH /users/{id}` (its owner's
  included), create administrators, download backups, restore, export and import the configuration,
  upload plugins, replace the TLS certificate, point the AI provider and the offsite copy elsewhere,
  and get agent install commands. Confirmed.
- **E3 Credential re-send.** Proxmox VE, Coolify, the AI provider and the offsite copy refuse a new
  address that keeps the stored secret. HTTP checks, scrape targets, and e-mail and ntfy channels do
  not: their stored password or token goes to whatever address is saved next. Confirmed. (TCP checks
  have no secret; Telegram tokens only ever go to Telegram; a webhook's secret is never sent, it only
  signs; Discord and Slack secrets are the address itself.)
- **E4 Heartbeat address.** Stored in clear and returned by `GET /settings`, which every viewer and
  read token may call. The address of a dead man's switch is a bearer secret: whoever has it can ping
  it and hide Epiak's death. Confirmed.
- **E5 Check headers and query strings.** `GET /checks` and `GET /checks/{id}` return header values,
  the request body and the URL with its query to every viewer. The same holds for the URLs of
  targets and webhook and ntfy channels. A failed HTTP check whose error the probe could not word
  keeps Go's text, which quotes the whole URL with its query; that text becomes the incident's
  reason, shown to viewers and sent in notifications. Confirmed. The audit log never records
  parameter values (only field names), the AI context document and the knowledge bundle do not carry
  check parameters, the MCP tools answer through the REST API with the caller's token, and the YAML
  export is for administrators only: none of these leak beyond the incident reason.
- **E6 Telegram acknowledge.** `telegram_ack_linked_only` is off on every installation, and the
  incident number comes from the button's callback data without checking that the incident was sent
  to that chat. Confirmed.
- **E7 Login throttling.** The block is read before the password is verified and the failure written
  after, so a burst passes the check together; a known user name (`admin`) can be kept locked out by
  anyone; behind a reverse proxy every client is the proxy's address. Confirmed.
- **E9 Login CSRF.** `/auth/login` is public, skips the CSRF header and accepts any content type, so
  a cross-site `text/plain` form can sign a browser in to another account. Confirmed. Every other
  write already needs the per-session CSRF header, which no form can send.
- **E10 Password change.** Not throttled, keeps the caller's session value, never revokes tokens.
  Confirmed.
- **E11 Status-page links in the log.** The request log writes the path, and a status page's path
  is its secret. Confirmed.
- **E12 Transport.** No HSTS; the HTTP server has no idle timeout and no body read deadline.
  Confirmed.
- **E13 Backup key derivation.** A restore accepts age work factors up to 2^22 (about 4 GiB). The
  other half of the finding is wrong: every backup password a person sets (`PUT
  /settings/backup-password`, a manual backup, `EPIAK_BACKUP_PASSWORD`) already needs 12 characters.

## User stories

### US1: A fresh install cannot be claimed by a stranger (P1)

At the first start without `EPIAK_ADMIN_PASSWORD`, Epiak makes a random one-time password for
`admin`, stores only its hash and writes it once to its log. Logging in with it leads only to the
password change. While no real password is set, `/restore` is refused; the person sets a password
first, then restores under *Settings → Backups*.

- If the log is lost before anyone logs in, a restart writes a new one-time password: while the
  first administrator still has to change their password, every start replaces it.
- An installation that already has an administrator with a real password starts exactly as before.
- `EPIAK_ADMIN_PASSWORD` (unattended installs, Docker Compose, Coolify) and `epiak demo` work as
  before.

### US2: A leaked token is not the keys to the installation (P1)

An API token, of any scope and any role, is refused (`403 session_required`) on the routes that
take over an account or the whole installation:

| Routes | Why |
|---|---|
| `POST /users`, `PATCH /users/{id}`, `DELETE /users/{id}` | accounts, passwords, roles |
| `POST /tokens`, `DELETE /tokens/{id}` | tokens |
| `POST /auth/password`, `POST /auth/logout` | (already) |
| `POST /me/telegram/link`, `DELETE /me/telegram` | who acts as this account from a chat |
| `GET /backups/{id}/download`, `POST /restore`, `PUT /settings/backup-password`, `PUT /settings/backup-offsite` | the whole database leaves or is replaced |
| `GET /config/export`, `POST /config/import/preview`, `POST /config/import/apply` | the whole configuration |
| `POST /plugins`, `PATCH /plugins/{name}` | code that runs inside Epiak, and the hosts it may reach |
| `PUT /tls` | who the server is |
| `PUT /ai/provider`, `DELETE /ai/provider` | where host data is sent |
| `POST /hosts/{name}/agent/install`, `POST /hosts/{name}/agent/update`, `POST /hosts/{name}/agent/uninstall`, `POST /agents/update` | root on monitored hosts |

Everything else a token's role and scope allow stays reachable (`PATCH /settings` included: the
install runbook sets the agent address with a token). A contract test lists every route with its
class (public, token, session); a new route fails it until it is classified, and every MCP tool must
sit on a token route.

### US3: A stored secret goes only where it was given for (P1)

Changing the address of an HTTP check, a target, an e-mail channel (host or port) or an ntfy channel
(server) without giving the secret again is refused: `400 new_address_needs_secret` on the secret's
field. The same address with another path or query keeps it. Removing authentication still works.

### US4: Viewers read no secret (P1)

- `GET /settings` no longer returns the heartbeat address: it says `has_heartbeat_url` and
  `heartbeat_host` (scheme and host). The address is sealed at rest like the other secrets; an
  existing address is sealed at the first start after the upgrade. The screen edits it as a secret
  (replace, remove). The configuration export writes it as a placeholder that keeps the stored value
  on import.
- For a caller below administrator, checks come without header values, without the request body and
  with URLs cut before the query; targets and webhook and ntfy channels come with URLs cut before the
  query. Administrators, who can edit them, see everything as before.
- A probe failure never quotes the checked URL: the network error alone is kept.

### US5: Telegram acknowledges only what it was sent (P1)

- A new installation starts with "Only linked accounts acknowledge" on. An existing installation
  keeps the value it has: the column was created with 0, and nothing tells "never chosen" apart from
  "chosen off", so turning it on by surprise would stop every acknowledgement of a team that never
  linked its accounts. The changelog and SECURITY.md tell administrators to turn it on.
- A press acknowledges an incident only if that incident's message was sent to the chat where the
  button was pressed; any other number is answered "not open" and changes nothing.

### US6: Throttling that cannot be raced, locked against the owner, or fooled by a proxy (P2)

- Each attempt is counted, atomically, before the password is verified. A blocked key refuses at
  once, without verifying.
- A successful login leaves a device cookie (random, 256 bits, stored hashed, 90 days, sent only to
  `/api/v1/auth/login`). An attempt that carries a valid device cookie of that user is counted on its
  own key, not on the user's or the address's: someone else's failures cannot lock out a browser
  that has logged in before. A new browser during an attack waits like everyone else.
- `EPIAK_TRUSTED_PROXIES` (start-up option, comma-separated addresses or CIDRs): only a request
  whose peer is listed has its client taken from `X-Forwarded-For` (the rightmost address that is
  not itself a listed proxy). Sessions, the audit log, login throttling and the public status page
  limiter all use that address. *Settings → Server* shows the list, read-only.

### US7: Smaller hardening (P2)

- **E9** `POST /auth/login` and `POST /panels/claim` need `Content-Type: application/json` (415
  `json_required`) and refuse `Sec-Fetch-Site: cross-site` (403 `cross_site`).
- **E10** A wrong current password counts on its own throttle key. A password change ends every
  session of the user, the caller's included, and gives the caller a new one. "Also revoke my API
  tokens" on the password screen revokes them.
- **E11** The request log writes `/api/v1/public/status/…` and `/status/…`: no part of the link (review finding 3).
- **E12** `Strict-Transport-Security: max-age=604800` (7 days; 180 at first, shortened after review
  finding 7 so a return to a self-signed certificate is not out of reach for half a year) on every answer when Epiak serves TLS with a
  certificate an administrator installed (never with the self-signed one, which a browser could then
  no longer be told to accept, and never in `--insecure-http` mode, where the proxy decides). An idle
  connection closes after 2 minutes; a request with a small body must finish sending it in 30 s.
- **E13** A restore refuses work factors above 2^18 (256 MiB, age's own default) with
  `backup_damaged`.

## Requirements

- **FR-001** At the first start without an unattended password, the administrator's password is 26
  random base32 characters (130 bits), logged once at warn level in the message (not in an attribute,
  which the logger would redact), stored only as an Argon2id hash; `must_change_password` stays set.
- **FR-002** At every start, while a user still has `must_change_password` set, its password is
  replaced by a new one-time password, logged the same way.
- **FR-003** `POST /restore` needs a changed password (`403 password_change_required`) and always
  `confirm=true`; it always takes a pre-restore backup.
- **FR-004** The routes of US2 are `sessionOnly`. `internal/api/testdata/routes.txt` classifies
  every route; the test fails on any route missing from it, any line that is not a route, any class
  that does not match the route's access, and any MCP tool on a route not classified `token`.
- **FR-005** `new_address_needs_secret` (field `secret` for checks and channels, `auth.secret` for
  targets) when the endpoint changes and the stored secret would be kept. Endpoint: scheme and host
  with port for URLs; host and port for e-mail. Imports (`configio`) go through the same stores and
  get the same refusal.
- **FR-006** Migration 0044 adds `settings.heartbeat_url_sealed`; the address is sealed with the
  associated data `settings/heartbeat_url`, and the clear column is emptied on every write and at
  start.
- **FR-007** Migration 0044 sets `telegram_ack_linked_only = 1` only when no user exists yet (a new
  database).
- **FR-008** Every new API error code has a message in `locales/en.json` and `locales/pt-BR.json`;
  every new UI string is in both UI locales.
- **FR-009** Migrations are forward-only. Existing sessions, tokens, channels, checks and settings
  keep working after the upgrade; only the routes of US2 refuse tokens that reached them before.

## Success criteria (attacks that must fail)

- **SC-001** On a fresh install without `EPIAK_ADMIN_PASSWORD`, `admin`/`admin` gets
  `401 invalid_credentials`. (`TestFirstStartNoDefaultPassword`)
- **SC-002** With the one-time password and the password not yet changed, `POST /restore` gets
  `403 password_change_required`. (`internal/e2e` `TestStory4`)
- **SC-003** An administrator's read-write token gets `403 session_required` on every session route,
  `PATCH /users/<own id>` with a password included. (`TestTokensReachOnlyTheirRoutes`)
- **SC-004** Changing an HTTP check's URL to `https://attacker.example/` without a secret gets
  `400 new_address_needs_secret`, and the probe never sees the stored credentials there; the same
  for a target, an e-mail host and an ntfy server. (`TestCheckNewAddressNeedsSecret`,
  `TestTargetNewAddressNeedsSecret`, `TestChannelNewAddressNeedsSecret`)
- **SC-005** A viewer's `GET /settings` does not contain the heartbeat address; a viewer's
  `GET /checks/{id}` contains neither a header value, the body nor the query; a viewer's target and
  channel URLs have no query. (`TestViewerReadsNoSecret`, `TestTargetQueryHiddenBelowAdmin`, `TestHeartbeatURLIsSealed`)
- **SC-006** A Telegram press with the number of an incident never sent to that chat acknowledges
  nothing. (`TestPressForAnotherChatsIncident`)
- **SC-007** 50 concurrent wrong logins verify at most 5 passwords; with 100 failures from other
  addresses on `admin`, the browser with a device cookie still logs in; behind a trusted proxy two
  clients are throttled apart, and an untrusted peer's `X-Forwarded-For` is ignored.
  (`TestBurstIsCountedBeforeVerifying`, `TestDeviceSurvivesSomeoneElsesFailures`,
  `TestClientAddressBehindTrustedProxy`, `TestThrottlingBehindAProxy`)
- **SC-008** A `text/plain` login is refused with 415; a cross-site one with 403.
  (`TestLoginRefusesCrossSiteForms`)

## Behaviour an administrator will notice after upgrading

1. Scripts that used a token on the routes of US2 get `403 session_required` (configuration
   export/import, backup download, agent install commands, TLS upload, user and token management).
2. A first start without `EPIAK_ADMIN_PASSWORD` prints a one-time password instead of using
   `admin`. An installation still waiting for its first login gets a new one-time password at the
   upgrade: read it in the log.
3. Restoring onto a fresh install needs the password set first.
4. Viewers and operators no longer see header values, check bodies or query strings; the heartbeat
   address is shown only as its host, to everyone.
5. Editing the address of a check, target or e-mail/ntfy channel that has a secret needs the secret
   again.
6. A password change signs out every other session and asks nothing new of the current one; an
   option revokes the user's API tokens.
7. Behind a reverse proxy, set `EPIAK_TRUSTED_PROXIES` to get real client addresses in the audit log
   and per-client login throttling.
8. Telegram: turn on "Only linked accounts acknowledge" (new installations start with it on).

## Tasks

- [x] T001 Spec and `contracts/rest-api.yaml`.
- [x] T002 E1: one-time first-start password, renewed at start while pending; `/restore` after the
  change; tests; guides (EN + pt-BR), compose comment, install-with-AI runbook, e2e first start.
- [x] T003 E2: session-only routes, `testdata/routes.txt` and its contract test (MCP tools
  included), tokens screen hint, guides that used tokens on those routes.
- [x] T004 E3: endpoint guard on checks, targets, e-mail and ntfy channels; catalog code; tests.
- [x] T005 E4: heartbeat sealed, migration 0044, write-only field on the screen, export
  placeholder; tests.
- [x] T006 E5: redaction for non-administrators (checks, targets, channels); probe reasons without
  the URL; tests.
- [x] T007 E6: linked-only on new databases (0044); the incident must have been sent to the chat;
  tests.
- [x] T008 E7: atomic throttle, device cookie, trusted proxies (flag, `/status`, screen); tests.
- [x] T009 E9, E10, E11, E12, E13 with tests; password screen option.
- [x] T010 Lab: targeted tests, gofmt, vet, golangci-lint, checkheaders, vitest, lint, check; the
  full `go test ./...` once.

## Proposal for a later run: signed agent updates (E8) and the agent unit's hardening

### Signing

- **What signs.** An Ed25519 release key, held outside CI's default token (a repository secret
  available only to the release job, with an environment that needs the maintainer's approval).
  The release job signs `SHA256SUMS` (one signature for every artifact) with the existing
  `internal/pluginsign` format; `SHA256SUMS.sig` is published next to it.
- **Where the public key lives.** Compiled into the agent (`internal/agent/update/releasekey.go`,
  like `internal/pluginsign/officialkey.go`), as a list of two keys, current and next, so a rotation
  never strands an agent. The server cannot choose or add a key: no key in `agent.yaml`, no key in
  any request.
- **What the agent checks.** The update request carries `SHA256SUMS` and its signature besides the
  binary's hash. Before the trial run, the agent verifies the signature with an embedded key, finds
  its own artifact's line, checks the downloaded bytes against it, and refuses a version lower than
  its own (`internal/version`). Then the existing trial-then-swap. A development build with no
  embedded key keeps today's checksum path and says so in its log.
- **The server.** `agentdist` verifies the same signature on what it fetched from the release and
  never offers an unsigned version to agents; `AgentAutoUpdate` pushes only verified versions.
- **The install script** stays POSIX sh and trusts the pinned server for the first binary, then runs
  `epiak-agent verify` (a new subcommand) on it before installing the unit; a failure stops the
  install.
- **Roll-out to existing agents.** Agents up to the last unsigned version cannot verify anything.
  Release N ships the key and the verification code, and is still delivered the old way (its hash
  from the server, as today): that update is the last one trusted without a signature. From N+1 on,
  an agent at N or later refuses any unsigned update. The server keeps offering N to agents older
  than N, so every agent passes through N.

### systemd hardening of `epiak-agent.service`

What the agent does: writes its own binary (`/usr/local/bin/epiak-agent`) and its state
(`/var/lib/epiak-agent`, `/etc/epiak` for its certificate); reads `/proc`, `/sys`, the journal and,
soon, the Docker socket; runs root-owned local checks and actions with `/bin/sh -c` as root, and
those may restart services, write anywhere or use the network.

Safe for every agent:

```
ProtectSystem=full          # /usr, /boot, /efi read-only; /etc stays writable (actions may need it)
ReadWritePaths=/usr/local/bin /var/lib/epiak-agent
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
ProtectClock=yes
RestrictSUIDSGID=yes
LockPersonality=yes
RestrictRealtime=yes
RestrictNamespaces=yes
SystemCallArchitectures=native
```

Not safe while actions run in the agent's own process tree: `ProtectSystem=strict` and
`ProtectHome=` (an action that writes `/etc` or a home directory fails), `NoNewPrivileges=yes` (an
action that uses `sudo` or a setuid helper fails), `PrivateDevices=yes` (disk and SMART collectors),
`CapabilityBoundingSet=` restrictions (`systemctl restart`, ping sockets, port checks), and
`ProtectProc=invisible` (the process collector reads every PID). The stricter unit comes with the
later split into a non-root agent and a small root helper that only runs actions; until then the
unit carries the safe set, and SECURITY.md says what root is used for.
