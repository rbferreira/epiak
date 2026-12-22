# Feature Specification: Proxmox VE and Coolify as Plugins

**Feature Branch**: `pve-coolify-plugins`

**Created**: 2026-11-16

**Status**: Draft

**Input**: Issues #135 (Proxmox VE as a plugin) and #136 (Coolify as a plugin): follow-ups 2 and 3
of ADR-0017.

**Decisions this spec builds on**: ADR-0017 (what a plugin is and how it runs; its Confirmation
list asks that Proxmox VE as a plugin passes spec 005's cluster scenarios against `bench/pvesim`,
and follow-up 3 asks the same of Coolify against spec 012), spec 067 (the host, the seam and the
Go kit, merged and in production), spec 005 (the Proxmox VE reader and `bench/pvesim`), spec 012
(the Coolify reader and its simulator), ADR-0011 (the budget), ADR-0004 (the size limit). No new
ADR.

## What this spec is, and is not

It writes the two plugins with the kit and **proves** they see what the built-in readers see. It
does **not** replace or switch off the built-in readers, and it does not touch the migration of
connected clusters and instances. The project's signing key does not exist yet, so these plugins
show the "unofficial" disclaimer; the switch-over is a later part (see *Later part*).

## User Scenarios & Testing

### User Story 1 - The Proxmox VE plugin returns what the reader returns (P1)

1. **Given** a cluster (URL, API token, certificate fingerprint), **When** the plugin discovers,
   **Then** every node is a `node` and every guest a `guest` (QEMU) or `container` (LXC) whose
   `parent` is the node it runs on, with the id (`node/pve-00`, `qemu/104`, `lxc/129`), the name,
   the address and the up/down state the built-in reader derives, the identifier `proxmox.vmid`
   and labels.
2. **Given** a guest that migrates, a node that goes offline, a guest that is stopped, **Then** the
   answer follows, as the built-in reader's does (spec 005's scenarios).
3. **Given** a token that is not read-only, one Proxmox refuses, or a certificate that is not the
   pinned one, **Then** `test` fails with a code and message the screen shows; `discover` fails the
   same way, and nothing was changed on the cluster (the plugin only sends GET).

### User Story 2 - The Coolify plugin returns what the reader returns (P1)

1. **Given** an instance (URL, read token, optional fingerprint), **When** the plugin discovers,
   **Then** every server is a `node` and every application, service and standalone database an
   `application`, `service` or `service` (database) whose `parent` is its server, with the ids
   `server/<uuid>`, `application/<uuid>`, `service/<uuid>`, `database/<uuid>`, and the state the
   built-in reader derives (spec 012's scenarios: healthy, app-exits, server-unreachable,
   api-down, unauthorized).
2. Secrets Coolify returns in `/api/v1/resources` (git passwords, database passwords, webhook
   secrets) are never decoded, logged or returned (spec 012, FR-008).

### User Story 3 - The proof (P1)

A test runs each plugin **through the plugin host** (`internal/plugin`, wazero, the limits of
ADR-0017) against the simulator the built-in reader is tested with (`bench/pvesim` as a process,
`bench/coolifysim/sim` in process), runs the built-in reader against the same simulator, and
compares: objects, parents, addresses, up/down state, and the hosts, dependencies and ping checks
that `inventory.SyncPlugin` and `SyncProxmox`/`SyncCoolify` produce from them. A difference is
fixed in the plugin, or listed in the test with the reason (*Known differences*), so that it
cannot grow unnoticed.

### User Story 4 - A worked example for authors, and a build (P2)

The guide points to both as the worked examples (one stateful-looking source with a slow part, one
with secrets in the answer). `make plugins` builds the modules from source; nothing binary is
committed.

## Requirements

- **FR-001** Each plugin is a `package main` written with `pluginkit` only; no other dependency;
  GET requests only; every request through `epiak.http` to the host of the `url` setting.
- **FR-002** Same ids, names, parents, addresses and up/down states as the built-in reader's
  members (`inventory.ProxmoxMembers`, `inventory.CoolifyMembers` and the state rules of
  `proxmoxSync` and `coolifySync`), except what *Known differences* lists.
- **FR-003** Settings are the connection form's: Proxmox VE `url`, `token_id`, `secret` (secret),
  `fingerprint`; Coolify `url`, `token` (secret), `fingerprint`.
- **FR-004** `test` does what the built-in `Check` does (Proxmox VE: version, and a token that can
  only read; Coolify: version and servers).
- **FR-005** A test fails if the plugin sends anything but GET to the simulators, or if the planted
  secrets of the Coolify simulator appear in the objects, labels, errors or the module's log.
- **FR-006** The modules are built from source by a Makefile target and by the tests; skipped with a
  message without a Go toolchain; no test contacts a real Proxmox VE or Coolify.
- **FR-007** The guide (en and pt-BR) names the two plugins as worked examples.

## Known differences (and why)

Written while building; the test pins every one of them.

1. **Series and backups.** The built-in readers write `proxmox_*` and `coolify_*` series and the age
   of each guest's last backup; a plugin's `metrics` are validated and ignored by the host (spec 067,
   assumption 9). The plugins return no `metrics`. Writing series from plugins is part of the
   switch-over.
2. **"Has run" memory.** The built-in readers remember that a guest or resource was seen running
   (`proxmox_ran`, `coolify_ran`): one that exited from its first read stays quiet, one that ran and
   stopped is heard. A plugin keeps no state and the host keeps no such memory for plugin objects.
   The plugins report the stopped or exited object as `down` (never lose a failure silently), so a
   guest or application that has never run and is stopped is a *false alarm* until the host learns the
   rule (*Later part*).
3. **Maintenance of stopped guests.** `pveStopped` puts a never-run, not-at-boot stopped guest (and
   what depends on it) in maintenance; the plugin reports it `stopped`, which the host leaves quiet,
   but dependents are not held. Same fix in the later part.
4. **Pings and adoption of guests.** The built-in reader gives a running guest with an address a ping
   check and adopts a host by a guest's name or address; the plugin host (spec 067, assumption 8)
   never pings or adopts a guest, container, application or service (the finer matching is #115).
5. **Slow reads.** The built-in reader reads each guest's configuration and addresses every 15 minutes
   and carries them; a plugin keeps nothing between calls, so it reads them on every call (every
   discovery interval, 60 s by default): about two extra requests per guest, sequential. Measured on
   the benchmark's profile (10 nodes, 200 guests, `bench/pvesim`, default limits 30 s and 64 MiB): the
   built-in reader's full read 0.36 s, the plugin's discovery 1.0 s. Two consequences. A node
   Proxmox VE lost is not asked about its guests (the requests would fail and spend the call), and the
   plugin stops asking after 20 s: so while a node is offline its guests' start-at-boot is unknown and
   they are quiet where the built-in reader, which carries its last slow read for 15 minutes, reports
   the ones that start at boot. The incident engine holds those guests under the node's own failure
   either way. The test pins it. A guest of an online node whose configuration was not read (a request
   that failed, or the 20 s gone) is reported `unknown`, never `stopped`, and a read that cannot tell
   leaves the last report of that host standing: a failure is not cleared by a read that did not see.
6. **Certificate confirmation.** The built-in form shows the fingerprint of an untrusted certificate to
   confirm; a plugin has no such step. Without a pinned fingerprint the call fails with the
   certificate error. A CA (`CAPEM`) cannot be set on a plugin.
7. **Coolify's answer size.** `/api/v1/resources` carries about 80 KiB per resource; the built-in reader
   streams it (64 MiB). A plugin's answer cap is 4 MiB by default and 16 MiB at most, so an instance of
   more than about 50 resources needs the administrator to raise the cap (and the memory ceiling).

## How official plugins ship (decision, measured, not built here)

ADR-0017 says official plugins ship installed and switched off. The measurement, on the lab, of the server
(`go build -trimpath -ldflags "-s -w"`, the UI embedded, `make size` counts 10^6 bytes):

| | amd64 | arm64 |
|---|---:|---:|
| server as it is on main | 43.20 MB | 40.17 MB |
| + both modules embedded as they are (5.41 MB + 4.92 MB of WebAssembly) | 53.53 MB | 50.46 MB |
| + both modules embedded gzip-compressed (1.46 MB + 1.34 MB) | **46.00 MB** | **43.00 MB** |
| limit (ADR-0004, raised to 50 MB on 2026-11-16) | 50 MB | 50 MB |

**Embedding the modules as they are crosses the limit on both architectures (+10.3 MB), so it is not
done. Embedding them gzip-compressed costs +2.80 MB and fits, with 4.0 MB left on amd64.** The decision
proposed, and left for the switch-over because it only makes sense once the modules can be signed:

1. `make release` builds the modules (`make plugins`), compresses them (`gzip -9`) next to their `.sig`
   files, and embeds them in the server (`go:embed`, in a package of its own under `internal/plugin`).
2. On start, a module whose name is neither in the `plugins` table nor in the data directory's
   `plugins/` folder is unpacked there and picked up by the folder scan that exists (installed,
   switched off). A list of the names already offered is kept in the settings table, so a plugin an
   administrator removed is not put back by the next start.
3. Each further official plugin costs about 1.4 MB: two or three more fit under 50 MB. Past that,
   plugins would ship beside the binary in the release (the data-directory route, with the update
   check of ADR-0017), not inside it.

Why not now: with no key these would appear in Settings › Plugins on every installation as
*unofficial* plugins next to the built-in readers they duplicate, and the brief of this wave keeps the
built-in readers as they are.

## Later part: the switch-over (needs the signing key)

1. The maintainer creates the project key (ADR-0017); the release pipeline signs the two modules;
   the public key goes in `internal/plugin/officialkey.go`. They are then official.
2. The host learns the rules of differences 2 to 4 (a "has run" memory for plugin objects, the
   maintenance of stopped guests, pings of guests), and writes series from `metrics` (difference 1).
3. Migration of connected clusters and instances: a cluster row becomes a plugin instance with the same
   name, URL, token (sealed) and fingerprint, **adopting** the hosts it already created (the link
   columns move from `proxmox_cluster_id` to `plugin_id` in one transaction), after which the built-in
   reader of that cluster is switched off. Rollback is the reverse.
4. The built-in screens (Settings › Proxmox VE, Settings › Coolify) and readers are removed in a
   release of their own, after a release in which both exist.

## Assumptions

Written for the maintainer, who could not be asked.

1. **Place and shape.** `plugins/` at the repository root is **one Go module** with one `main`
   package per plugin (`plugins/proxmox`, `plugins/coolify`), requiring `pluginkit` with a `replace`
   to the kit next to it, as the template does. One module, because the two share a kit version and
   a lab step; a nested module, because `wasmexport` programs must stay invisible to `./...` of the
   server. They are not part of the `pluginkit` module so that the kit stays the contract and the
   official plugins stay examples of an author's own module.
2. **Identifiers and labels.** The built-in readers set no labels on hosts, so labels here are
   information only: Proxmox VE `type` (`node`, `qemu`, `lxc`), `node`, `cluster`, `tags`;
   Coolify `kind`, `engine`, `status`. Identifiers: `proxmox.vmid` for guests, `hostname` for nodes,
   and `mac` for the first network card of a guest (parsed from its configuration), for #115.
3. **Coolify databases are objects of kind `service`** (the contract has no `database`), with the label
   `kind=database` and `engine`.
4. **The build is from source, the shipping is a later step.** `make plugins` builds
   `bin/plugins/proxmox.wasm` and `bin/plugins/coolify.wasm`. How an official plugin ships *installed
   and switched off* is decided below, with measurements, and not built here.
