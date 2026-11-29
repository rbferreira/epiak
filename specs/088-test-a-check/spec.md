# Feature Specification: A "Test" action in the check editor

**Feature Branch**: `check-test`

**Created**: 2026-11-29

**Status**: In progress

**Input**: The maintainer asked for the one thing spec 080 left out on purpose: a way to run a check
once, from the editor, with the values in the form, before saving it.

**Decisions this spec builds on**: spec 002 (checks and the prober, `internal/probe`), spec 006
(every write route has a screen; roles), spec 010 (the AI provider's **Test**, which runs with the
form as typed), spec 037 (a channel's test send), spec 080 (the JSON expectation, whose spec says a
Test would be "a new API write with its own screen and permissions, a separate decision"). No ADR:
nothing structural changes; one route that writes nothing.

## What is missing today

1. **A check is judged only after it is saved.** Someone who writes a URL, a header, a port or an
   expectation learns whether it works by saving the check and waiting for its first run — up to a
   minute with the confirmation time, six hours for a speed check. A typo becomes a saved check,
   an incident, a notification and a series before anyone sees it was only a typo. Editing an
   existing check is worse: the change is already live while it is being tried.
2. **A JSON expectation is written blind.** Spec 080 gave the HTTP check a path, a comparison and a
   value, but nothing shows what the path actually finds. `data.items[0].state` against a body that
   has `data.items[0].status` is a missing path, and the only way to learn it is to save and read
   the incident's reason.

## User story

### US1: Run it now, without saving (P1)

In the check editor, beside **Save**, a **Test** button runs the check once with the values in the
form and shows the result under the form: "Up in 42 ms", or "Down: no answer within the time limit".
With a JSON expectation it also says "Value found: degraded", so the path can be corrected before
anything is stored.

- Nothing is stored: no check row, no incident, no series, no last result. The one record is an
  audit entry (see the review below). The check being edited keeps its version, its schedule and
  its last result; a check being created does not exist yet.
- The values are validated exactly as **Save** validates them, and a field that would be refused is
  refused here with the same error, on the same field.
- One run, with the check's own timeout, never longer than 15 seconds: a test is somebody waiting in
  front of a form, not a scheduled run.
- The result belongs to the form as it was when Test was pressed. Changing any field clears it.

**The secret of a check being edited.** The form does not send a stored password or token again. A
test of an existing check may use the stored secret, but only while the address it would go to is
the stored one: a secret typed for `web1.example.com` must never be sent to an address someone has
just written in the form. When the address changed and no new secret was typed, the test is refused
with the same `auth_incomplete` error the editor already shows, and nothing is sent.

## Requirements

- **FR-001** `POST /api/v1/checks/test` takes the body of `POST /checks` (name, type, params, timing,
  secret) and an optional `id` of the check being edited. It answers
  `{"state": "up"|"down", "latency_ms": <number>, "reason": {"code": "…", "params": […]} | null,
  "detail": {…}}`. The reason is the prober's own code with its parameters, as Epiak carries every
  coded failure; `detail.reason_text` is the same reason in the reader's language, and
  `detail.json_found` is the value at a JSON path, cut at 100 characters, when there is one.
- **FR-002** The input is validated by the same code the create route uses (`validateCheck`), with
  the host's address resolved as creation resolves it. No second copy of the rules.
- **FR-003** One probe runs through `internal/probe`, with `min(timeout_s, 15s)`. Nothing is written:
  no check, no incident, no series, no configuration change; one audit entry `check.test` (who, the kind, the address
  without query string, fragment or credentials, and whether it was up: never the secret, never
  the answer).
- **FR-004** With `id`, the host is the stored check's (a check's host cannot change) and the stored
  secret is opened only when the address is unchanged: `url` for http and speed, `address` and
  `port` for tcp and tls, `address` for ping, `name` and `server` for dns. A different type is a
  different address. Otherwise `auth_incomplete` on `params.auth_kind`, as creation answers.
- **FR-005** The role is the one editing a check needs (`PermAdmin`); a viewer gets 403, and so does
  an API token with read scope: the route sends packets to an address somebody typed.
- **FR-006** One test in flight per user, whatever its sessions and tokens (not as the event streams
  count, which give a token its own), and four in all. Twelve tests per user in a minute. Over
  either, 429 `check_test_busy` or `check_test_rate`, whose messages are in both server catalogs.
- **FR-007** The editor's **Test** button is disabled while the form is invalid or a test is running.
  The result line is one line under the buttons, and clears when any field changes.
- **FR-008** Every string is in `web/app/src/locales/en.json` and `pt-BR.json`; the route is in
  `screens.json` with the screen that calls it; the contract of this spec documents it.
- **FR-009** The guide says what Test does and what it does not do, in English and Portuguese.

## Success criteria

- **SC-001** An API test against an `httptest` server: state up, a latency, and as many checks after
  the test as before it.
- **SC-002** A failing JSON expectation answers `http_json_equals` with its parameters and the value
  found in `detail`; a passing one answers the value found too.
- **SC-003** An invalid body answers the same code and field creation answers; a viewer and a
  read-scope token get 403; the route is in `screens.json`.
- **SC-004** The stored secret is used when the address is unchanged (the server sees it) and not
  used when it changed (`auth_incomplete`, and the other address sees no secret).
- **SC-005** A second test while one is running gets 429 `check_test_busy`.
- **SC-006** vitest covers the body the editor sends and the result line's key and parameters;
  gofmt, vet, the Go tests, the linter, tsc, eslint, vitest, the build and the catalog check pass.

## Decisions taken without the maintainer (conservative, and reversible)

- **The words come from the server.** The API already turns every coded reason into the reader's
  words (`reasonText`, the decision of 2026-11-13 that Epiak is bilingual) and sends the code beside
  them. The test answer does the same, so the editor shows `detail.reason_text` as the check page
  shows `last_error`; a second set of reason strings in the UI catalogs would drift from the first.
- **A changed address refuses, it does not run without the secret.** The update route keeps the
  stored secret whatever the address, because it is saving a check an administrator wrote. A test
  sends the secret now, to what is in the form, so it asks for it again instead.
- **An audit entry** (changed by the review of 2026-11-29). The first version wrote none ("the
  audit log is a record of changes"); but a test is a request the server makes to an address
  somebody typed, with the timing and a slice of the answer coming back at once, and that is
  something an administrator may need to find later.
- **A speed check cannot be tested** (changed by the review). The first version capped every kind
  at 15 s, but a speed run needs two phases of 8 s and its timeout starts at 20 s: the button could
  only ever say "down", which is false. The route answers `invalid_choice` on `type` and the
  editor does not show the button.

## Left out

- Testing a `local` check: only its host's agent defines and runs one (spec 003).
- Testing several checks at once, a history of tests, and a test from the check's page.
- Running the test from an agent's vantage point (spec 019): it runs from the server, as a check
  does.

## Tasks

- [x] T001 This spec and its contract.
- [x] T002 `internal/inventory`: validate and resolve a check for one run without storing it, with
  the stored secret only for an unchanged address.
- [x] T003 `internal/jsonexpect` and `internal/probe`: the value at the path travels with the result,
  even when the expectation holds.
- [x] T004 `internal/api`: the route, the answer, the one-in-flight rule, the catalog message, with
  tests; `screens.json`.
- [x] T005 UI: the model (`.ts` and its vitest), the Test button and the result line, both catalogs.
- [x] T006 Docs: `checks.md` and its pt-BR twin.
- [x] T007 Lab: gofmt, headers, vet, the Go tests, the linter, tsc, eslint, vitest, build and check.
- [x] T008 Review of 2026-11-29: the address comparison, redirects, limits, audit, parameters, the
  found value, the live region, wrapping; their tests (`checktest_review_test.go`,
  `sametarget_test.go`, `check-test.test.ts`, `e2e/check-test.spec.ts`).

## Review of 2026-11-29

An independent review gave 11 leads; each was checked in the code. The tests named are in
`internal/api/checktest_review_test.go` unless said otherwise.

| # | Lead | Verdict | Where |
|---|------|---------|-------|
| 1 | The stored secret follows a redirect to another host | **Real, fixed.** Go forwards `Authorization` to the same host name on any port and to subdomains, and the first partial fix replaced the redirect policy without Go's limit of 10 hops (a loop would have run to the deadline). The prober now strips the header on any hop to another scheme, host or port and keeps the limit. | `TestCheckTestRedirectKeepsTheSecretHome` (another port of the same host name, another name for the machine, back home, a loop) |
| 2 | The test runs from the server, not where the check will run | **Not a defect.** Every check kind except `local` runs from the server (agents run only their own `local` checks, spec 003) and `local` is refused. Vantage point is listed under "Left out". | none needed |
| 3 | An unaudited, interactive read oracle | **Real, fixed.** One `check.test` audit entry per run. Compared with creating a check: the same reach (`CreateCheck` also lets an administrator point the server at any address and read the reason, a status or a found value in the incident), so Test adds speed and repetition, not content: the found value is cut at 100 characters, as the reason's is. Bounded accordingly: 12 a minute per user, 4 in flight in all. | `TestCheckTestAudit`, `TestCheckTestLimits` |
| 4 | "Per user" is not proved; the slot may outlive a disconnect | **Real, fixed.** `streamOwner` keyed a token on its own, so one user with N tokens had N tests; the slot is now keyed on the user. The slot is released with `defer`, the handler waits for the probe, and the probe's context is the request's: a client that leaves stops the probe and gets no second one before it ends. Every prober honours the context. | `TestCheckTestLimits` (a token and a session of one user, a second user), `TestCheckTestClientLeaves` |
| 5 | The result line is mounted with its content, so it may not be announced | **Real, fixed.** A `role="status"` region stays mounted, empty when idle, and the line is its content. | `e2e/check-test.spec.ts` (attribute and empty before the test) |
| 6 | Clearing the secret still tests with the stored one | **Real, fixed** by the partial work and kept: presence of the field, not its emptiness, decides. | `TestCheckTestStoredSecretAddressTricks` ("the secret cleared") |
| 7 | An empty string found reads as "no value" | **Real, fixed** (the partial work carried presence in `JSONFoundSet`; the editor now says "an empty text"). | `TestCheckTestFoundValues`, `foundLine` in vitest |
| 8 | A `|` in a value shifts the reason's parameters | **Half right.** The arity never changed: `coded` turns every `|` into `/`, so the split cannot over-count. But the value was altered. The answer now carries the prober's exact parameters (`Result.Args`) for the content and JSON reasons; the words in `reason_text` still use the stored form, where `|` is `/`, as every reason does. | `TestCheckTestFoundValues` |
| 9 | The central vitest assertion is circular | **Real, fixed.** The body is compared with a literal. | `check-test.test.ts` |
| 10 | An omitted `timeout_s` gives an expired context | **False.** `validateCheck` defaults the interval to 30 s and the timeout to 10 s before the run. Hardened anyway: `testTimeout` is never zero, negative or over 15 s. | `TestCheckTestDefaultsAndSpeed` (the guide's body, and `testTimeout`) |
| 11 | A long unbroken value overflows at 390 px | **Real, fixed.** `overflow-wrap: anywhere` on the line. | `e2e/check-test.spec.ts` |

Found in the review itself, beyond the leads:

- **The address comparison** compared strings; it is now strict (`sameTarget`): scheme and host in
  any case, an absent port is the scheme's default, the path and query byte for byte; a trailing
  dot, credentials, a fragment, a parse failure or an unknown type is "different". `TestSameTarget`
  (inventory) and `TestCheckTestStoredSecretAddressTricks`.
- **Speed checks** could only ever answer "down" (see Decisions); refused.
- **Nothing persisted by accident:** `TestCheckTest` counts the rows of every table before and
  after; only `audit_log` changes, by one. The probe package does not import the series store.
- **Context and goroutines:** the handler starts none; the probe is bounded by the request and the
  deadline; the audit entry is written with `context.WithoutCancel` so a client that left does not
  lose it.
- **The editor while a test runs:** the answer is kept with the form it was for, and shown only
  while the form is still exactly that one; a late answer for a changed form is dropped
  (vitest, and the third e2e test).
- **Left (not done, and why):** `reason_text` of a reason with a `|` in a parameter still shows
  `/` (the reason format is shared with notifications and stored incidents; changing it is a
  decision for the maintainer). The audit target keeps the URL's path, which may in rare cases hold
  a token; dropping the path would make the entry much less useful.
