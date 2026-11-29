# Feature Specification: Plugins, the Host and the Go Kit

**Feature Branch**: `plugins`

**Created**: 2026-11-16

**Status**: Draft

**Input**: Issues #133 (the plugin host) and #134 (the Go plugin kit), the first follow-up of
ADR-0017.

**Decisions this spec builds on**: ADR-0017 (everything about how a plugin runs, what it may reach,
who signs it and what it gives Epiak: this spec implements it and does not repeat it), ADR-0007
(sealed secrets), ADR-0011 (the resource budget), ADR-0004 (the boundary test pattern), spec 005
(Proxmox VE reader) and spec 012 (Coolify reader: "behind the same seams as the Proxmox reader so
both can move behind the plugin contract"). No new ADR.

**The seam.** Both built-in readers have the same three seams, and a plugin uses them unchanged in
shape: a *manager* that runs one loop per enabled source (`Reload`, `Start`, `Stop`, `Status`); a
`Sync` hook that turns one successful read into hosts, parents and dependencies in the inventory
(`inventory.SyncCoolify` → here `inventory.SyncPlugin`); and a `Report(key, failing, reason, at)`
hook into the incident engine, with the source's own node (`coolify:<name>` → here
`plugin:<name>`) as the parent of every host whose state it decides. The built-in readers are
untouched.

## User Scenarios & Testing

### User Story 1 - An administrator installs and switches on a plugin (P1)

1. **Given** a module uploaded in Settings › Plugins, or placed in `<data-dir>/plugins/`, **When**
   Epiak reads it, **Then** the plugin appears inactive with its name, version, the hosts it will
   reach and the credentials it needs, and nothing has been called except `describe`.
2. **Given** a module that is not a valid `epiak.plugin/v1` module (no `epiak_abi`, another ABI,
   built with an Extism kit, a malformed `describe`), **Then** it is refused with the reason, in the
   upload's answer and, for the folder, in the screen's "not installed" list; nothing is stored.
3. **Given** the plugin's settings (secrets sealed), **When** the administrator approves the hosts
   shown and presses *Test*, **Then** the plugin's `test` runs (or `discover` when it has none) and
   the screen shows the objects found, or the error.
4. **Given** an **unofficial** plugin (unsigned, or signed by another key), **Then** before
   activation, and on its page, the screen says it is someone else's code that the project did not
   review; activation needs the administrator to confirm that; no setting hides it.
5. **Given** an active plugin, **Then** every `interval` (default 60 s) its `discover` runs and its
   objects become hosts (a `node`/`server` a host with a ping when it has an address and is up; a
   guest, container, application or service a host that depends on its `parent`), kept in step as
   the Proxmox VE and Coolify readers keep theirs; removing the plugin removes the hosts it created
   and only unlinks the ones it adopted.
6. Installing, uploading, configuring, approving hosts, activating, deactivating, testing and
   removing are audited, and each has a screen.

### User Story 2 - A bad plugin cannot hurt the server (P1)

1. **Given** a plugin that allocates past its **memory ceiling** (default 64 MiB, at most 256) or
   runs past its **time limit** (default 30 s), **Then** the call is stopped, counts as a failure,
   and the server goes on.
2. **Given** a request to a host the administrator did not approve, or a redirect to one, **Then**
   it is refused before a connection is opened.
3. **Given** an answer over the cap (4 MiB, at most 16), **Then** the call fails.
4. **Given** a plugin that fails or is slow, **Then** an incident of its own opens for the plugin
   (`plugin:<name>`), as for an unreachable Proxmox VE cluster, and the hosts it decides are held
   under it, not one incident each; it closes when a call succeeds.
5. A module has no files, no environment, no arguments and no network of its own; stdout and stderr
   go to the log, at most 64 KiB per call.

### User Story 3 - Anyone can write a plugin, people or AI (P1)

1. The kit (`pluginkit/`, a separate Go module, standard toolchain, no TinyGo) hides the ABI behind
   `Describe`, `Test` (optional) and `Discover`, and gives an HTTP client over `epiak.http` and
   logging over `epiak.log`.
2. A **test harness** runs a built module on wazero with the same limits and checks it against the
   contract, naming exactly what is wrong (field path, expected, got), so an assistant can loop on it.
3. A **template** (with its own `AGENTS.md`) and a small **example** that reads a JSON HTTP API are in
   the repository; the guide (`docs/plugins/guide.md`, with a pt-BR twin) is one self-contained page.
4. A JSON Schema of the `describe`, `test`, `discover` answers and the http request and answer is in
   `docs/plugins/epiak.plugin.v1.schema.json`.

### User Story 4 - Official and unofficial (P2)

A plugin is **official** when its detached Ed25519 signature (`name.wasm.sig`, next to the module)
verifies against the project key embedded in the binary. The embedded key is **empty in this spec**:
every plugin is unofficial until the project's key is put in `internal/plugin/officialkey.go`.
`tools/signplugin` signs a module with a private key file given by path.

## Requirements

- **FR-001** The runtime is wazero (pinned), one runtime per plugin, only in `internal/plugin`; a test
  fails if any other package of the module imports it.
- **FR-002** The ABI is ADR-0017's table, exactly: exports `_initialize`, `epiak_abi` (returns 1),
  `epiak_alloc`, `describe`, optional `test`, `discover`; imports `epiak.http`, `epiak.log`; results
  `ptr<<32 | len`.
- **FR-003** `epiak.http`: only approved hosts, redirects only to approved hosts (and at most 5),
  answer cap, the call's deadline on each request, TLS with the system roots or a pinned fingerprint.
  Read only in intent: any method is carried, but the contract says a plugin reads (ADR-0017).
- **FR-004** Limits per plugin: memory ceiling, per-call time, discovery interval, answer cap, all
  changeable by the administrator within the bounds above.
- **FR-005** Plugin objects become hosts, parents/dependencies and the source-failure incident through
  the seam; the engine and the inventory know no source by name beyond its link.
- **FR-006** Every write route has a screen; configuration round-trips through `configio` (name,
  settings, secrets as placeholders, approved hosts, limits, active; the module bytes stay in the
  data directory).
- **FR-007** Everything user-visible is translated (`en`, `pt-BR`) and documented (guide, both
  languages).

## Success criteria

- Every test of ADR-0017's Confirmation list that belongs to this spec passes (see tasks).
- With no plugin installed Epiak behaves as before; the built-in readers are not touched.

## Assumptions

Written for the maintainer, who could not be asked.

1. **Extism code is not adapted.** The memory ceiling, the HTTP allow-list and the answer cap are
   written fresh over wazero's own API (`WithMemoryLimitPages`, `WithCloseOnContextDone`, a custom
   `RoundTripper`/`CheckRedirect`). So `NOTICE` and the file headers carry no Extism notice and
   `tools/checkheaders` is unchanged. If code is adapted later, add the notice then.
2. **A module is instantiated afresh for every call** (`_initialize` runs each time). Slower than a
   long-lived instance, but a plugin keeps no state between calls (the ADR's ids are stable because
   the plugin derives them from the source), and a runaway one leaves nothing behind.
3. **One stored plugin = one installed module under one name.** The name defaults to `describe.name`;
   uploading the same module again with `?name=other` installs it a second time under another name,
   which is how two clusters of one kind are read. The file is `<name>.wasm` (+ `<name>.wasm.sig`).
4. **Signature file**: raw 64 bytes or one line of base64 of the Ed25519 signature over the module's
   bytes. The embedded key is empty; the place is `internal/plugin/officialkey.go`.
5. **Hosts a plugin reaches** are the hosts of the settings named in `describe.hosts` (type `url`),
   plus the fixed `host:port` of the value as configured. The administrator approves them by name in
   Settings › Plugins; a changed URL needs a new approval, and a call to a host that is not approved
   fails with a clear error. Activation needs every such host approved.
6. **Unofficial plugins need an explicit confirmation to activate** (`acknowledge_unofficial: true`
   in the request, audited); the screen cannot send it without showing the disclaimer.
7. **Folder**: Epiak reads `<data-dir>/plugins/*.wasm` at start and on every *Rescan* (and when the
   list is opened). A file with no stored plugin is inspected and stored inactive (source `folder`);
   one the folder holds that changed since is re-inspected and deactivated (hosts re-approved).
8. **Objects**: kind `node` and `device` get a ping check when they have an address and state `up`
   (as a Proxmox node or a Coolify server does); `guest`, `container`, `application`, `service`
   never do and depend on `parent`. Their state comes from the plugin: `down` is failing, `stopped`
   and `unknown` raise nothing (the spec-020 "stopped is normal" rule is kept for hosts so marked).
   An adopted host is a host with the same name (kinds `node`/`device` also by address), as for
   Coolify; the finer matching of #115 is a later part.
9. **`metrics`** in `discover` answers are validated and ignored in this spec: writing series needs
   the Proxmox VE plugin's decisions (#135).
10. **Update check, signing in the release pipeline, Proxmox VE and Coolify as plugins, #115 matching,
    agent plugins** are later parts (ADR-0017 follow-ups 2 to 5), not here.
11. **The kit's exports live in the kit package** (a non-`main` package can carry
    `//go:wasmexport`, checked on Go 1.27), so a plugin is `package main` with a `main()` that calls
    `pluginkit.Run(...)`; the author writes no ABI.
12. **The harness is its own small host** in the kit's module (`pluginkit/harness`), because the
    kit's module must not import the server (`internal/`). It implements the same limits and the same
    approval rule; a test in the server runs the example under both.
13. **Plugins are not offered on the panel session and need the administrator role** for every route,
    reads included (settings can hold secrets' names and the hosts).
14. **Upload is the module's bytes as the request body** (`POST /plugins?name=&signature=`), not a
    multipart form: the UI's client already sends files that way, and a signature is one short line.
15. **Test needs the unofficial notice acknowledged too**, not only activation: Test runs the module
    with the secrets and the approved hosts. It does not need the plugin active, and an approved host
    is needed for the plugin to reach anything (it is told `host_not_approved` otherwise).
16. **Compiled modules are shared and stay in memory** (wazero's in-process compilation cache, as the
    ADR says). A 4 MiB Go module compiles in about 1 s the first time and holds about 8 MiB of
    compiled code; removing or replacing a plugin does not evict it before restart. Acceptable for a
    handful of plugins; a cache with eviction is a follow-up if people install many.
17. **Binary size**: wazero adds about 2.9 MB to the server (amd64 39.99 → 42.93 MB with the UI
    embedded; arm64 37.2 → 39.9 MB), which crosses the 40 MB limit of ADR-0004's size check on amd64.
    This spec does **not** change the limit (a structural decision, left to the maintainer); `make
    size` fails on amd64 until it is raised. The agent is unchanged (`tools/checkdeps` now forbids it
    to depend on `internal/plugin` or wazero).
18. **A host a plugin reads is owned by it** like the other readers' hosts: it cannot be renamed
    (`host_owned`), and the Host page names the plugin.
19. **The nested module `pluginkit/` is invisible to `./...` of the root module**: `go build ./...`,
    `go vet ./...`, golangci-lint and `tools/checkheaders` (which walks files, so it does see it) are
    unaffected; `make pluginkit` builds, vets and tests the kit and the template.
