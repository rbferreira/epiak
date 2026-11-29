# Contributing to Epiak

Thank you for wanting to help. This page is what you need to get a change merged.

By taking part you agree to the [Code of Conduct](CODE_OF_CONDUCT.md). A security problem does not
go in an issue: see [SECURITY.md](SECURITY.md).

## How Epiak is built

Code is the result of what has been written. Nothing is implemented without being specified, and
the order is:

1. **The constitution**, [`.specify/memory/constitution.md`](.specify/memory/constitution.md):
   the principles no decision may violate (lightweight and measured, everything in the UI and the
   API, secure by default, one problem one notification, and the others).
2. **Architecture decision records**, [`docs/decisions/`](docs/decisions/): every structural
   decision (language, storage, collection, alerts, license, plugins...) is an ADR. An accepted ADR
   is not rewritten; a changed decision gets a new one that supersedes it.
3. **A specification** in [`specs/`](specs/), one folder per feature: `spec.md` with user
   stories, requirements (FR-...), success criteria (SC-...) and tasks, and `contracts/` when the
   API changes. Look at the newest ones (`specs/078-hosts-redesign`, `specs/079-settings-lists`)
   for the shape; the blank templates are in `.specify/templates/`.
4. **Plan, tasks, code and tests**, in that order, with the tasks ticked as they are done.
5. **The look.** Every screen follows [`docs/design/DESIGN.md`](docs/design/DESIGN.md): tokens
   only (no raw colors), square corners, color only on what needs someone. Read it before you touch
   the interface.

A small fix does not need a spec: say what was wrong and add a test that fails without it. A new
feature, a change of behavior or anything structural starts with an issue, so we can agree on the
problem before anyone writes code. For a half-formed idea, use Discussions.

## Build and test

You need **Go 1.27** (`go.mod` pins the toolchain), **Node.js 22** (`web/app/.nvmrc`), and `make`.
A Linux machine is the reference; the checks below are what CI runs, on `ubuntu-latest`.

| Target | What it does |
|---|---|
| `make build` | Server and agent for linux/amd64 and linux/arm64 in `bin/` (`CGO_ENABLED=0`). |
| `make ui` | Builds the web interface into `internal/webui/dist`, embedded by the next Go build. Node.js is needed for this and the UI targets only. |
| `make release VERSION=v0.1.0` | The agents first, their checksums embedded in the server, then the server, and `bin/SHA256SUMS`. |
| `make test` | Go tests with the race detector (`CGO_ENABLED=1`). Some tests open a backup with the `age` command, so install `age`. |
| `make lint` | `golangci-lint run ./...` (v2). |
| `make headers` | Checks the license header of every source file. |
| `make pluginkit`, `make plugins` | Vet and test the plugin kit and the official plugins, which are Go modules of their own, and build the plugins to WebAssembly. |
| `make ui-check` | UI lint, unit tests, build, and the catalog, bundle-budget, license and casing checks. |
| `make ui-e2e` | Browser tests with Playwright against a fresh Epiak. |
| `make vuln` | `govulncheck ./...`. |
| `make licenses` | Every dependency linked into a binary must be on the allow-list, and every MPL-2.0 library must be named in `NOTICE`. |
| `make size` | The server binary must stay under its size limit. |
| `make check` | Everything CI checks, in order. |
| `make checklab` | Looks for addresses, host names or credentials from a private environment; see `make checklab`. |

While you work, run the narrowest thing: `go test ./internal/audit/...`, or
`cd web/app && npx vitest run src/routes/settings`. Run `make check` before you open the pull
request.

## What the checks enforce

These fail the build; they are not suggestions.

- **License header.** Every source file starts with `// Copyright The Epiak Authors` and
  `// SPDX-License-Identifier: Apache-2.0` (`make headers`; copy a neighbor).
- **Licenses.** Only Apache-2.0-compatible dependencies: Apache-2.0, MIT, BSD, ISC, 0BSD and, for
  libraries used unmodified, MPL-2.0 (listed in `NOTICE`). No GPL or AGPL, in Go or in npm.
  A new dependency needs a reason in the pull request.
- **Both languages.** Every user-facing string lives in `web/app/src/locales/en.json` and
  `pt-BR.json`, flat keys, with `_one`, `_other` and `_zero` for plurals; `npm run check` verifies
  parity. Notification and server-side strings live in `locales/`. Every API error code needs a
  catalog message.
- **Every API write has a screen.** A test fails if an endpoint that changes something is not used
  by the interface (constitution, principle III).
- **Bundle budget.** The web interface has a size budget (`web/app/scripts/budget.mjs`).
- **Interface rules.** TypeScript, CSS modules, tokens only, no sideways scroll at 390 px wide,
  accessible labels, roles and focus. UI logic goes in `*Model.ts` files with vitest tests; a new
  screen gets a Playwright test in `web/app/e2e/`.
- **No private data.** Examples use `192.0.2.0/24`, `198.51.100.0/24`, `2001:db8::/32`,
  `example.com` and `example.test`; never a real address, host name or credential.
- **Go style.** `gofmt`, the linters in `.golangci.yml` (including `misspell`), the standard
  library first, table tests next to the code. Database changes are numbered migrations in
  `internal/db/migrations/`, forward only.

## Commits and pull requests

- **Messages** are plain and imperative, in English, like the history: "Add a retry to the
  off-site copy", not "Added" or "fix stuff". Say what changed and why in the body when it is not
  obvious.
- **No trailers.** Do not add `Co-authored-by`, "Generated with" or any other tool-generated line
  to a commit or to a pull request. A commit carries its author and nothing else. You are welcome to
  use an assistant, and you are responsible for what you submit.
- **One topic per pull request**, small enough to review. Do not mix a refactor with a feature.
- Branch from `main`, keep the history readable, and open the pull request against `main`.
- Update the guide in `docs/guide/` (and `docs/guide/pt-BR/`) for anything a user would notice, and
  add a line under *Unreleased* in [CHANGELOG.md](CHANGELOG.md).
- A reviewer may ask for changes. That is normal, not a verdict.

## License of contributions

Epiak is licensed under the [Apache License 2.0](LICENSE). There is no CLA and no DCO sign-off.
As section 5 of the license says, unless you state otherwise, any contribution you intentionally
submit for inclusion is under the same terms, without extra conditions. Only submit what you wrote
or what you are allowed to submit under those terms.
