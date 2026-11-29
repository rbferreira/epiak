---
status: accepted
date: 2026-11-15
decision-makers: maintainer
---

# Run discovery plugins as sandboxed WebAssembly modules on wazero, with Epiak's own interface and Go kit

## Context and Problem Statement

The Proxmox VE reader of spec 005 and the Coolify reader of spec 012 are built into the server: once
a cluster or an instance is connected, its nodes, guests, servers and applications become hosts, with
their dependencies, and the incident engine treats a guest on a failed node as impacted. The
maintainer wants every such source of objects to be a plugin: an administrator switches on the ones
that fit the network, Epiak ships its own, and anyone can write a new one and load it without a new
Epiak build. Proxmox VE becomes the first plugin, Coolify the second, then Docker, Podman,
Kubernetes and XCP-ng (issues #133–#139).

Once several sources describe the same machine, a VM is at once a Proxmox guest, a host with an
agent and the target of checks. Epiak must show it as one object without merging what is not the same
(issue #115).

ADR-0002 left any plugin mechanism out on purpose. Five things must be settled before a spec:

1. How a plugin runs, so that a badly written one cannot take the server's resources.
2. What a plugin may reach, and how an administrator decides it.
3. How an official plugin is told apart from someone else's.
4. What a plugin gives Epiak, so incidents and dependencies work without knowing the source.
5. How objects from several sources become one.

The constitution bounds the answer: one binary, no mandatory external service, a measured budget
(Principle II); everything in the UI and the API (Principle III); simple outside (Principle V);
anything that reaches the network or holds credentials is the administrator's explicit choice and is
audited (Principle VI).

## Decision Drivers

* A plugin someone else wrote must not be able to exhaust the server's memory or CPU, nor reach
  anything the administrator did not approve.
* Loading a plugin needs no new Epiak build, no compiler on the server and no extra service.
* Writing a plugin must be easy and well documented for people and for AI assistants (plugins are
  increasingly written with AI).
* One coherent way to write a plugin, owned by the project: no patchwork of outside kits that Epiak
  cannot keep right (the maintainer, 2026-11-15).
* The disclaimer on unofficial plugins cannot be skipped.
* Proxmox VE as a plugin behaves as the built-in reader does today.

## Considered Options

* **A. wazero with Epiak's own host interface, adapting Extism's code** (chosen).
* **B. Extism's SDK in the server, with Epiak's Go kit wrapping Extism's Go kit.**
* **C. wazero with Epiak's own host interface written from scratch.**
* **D. A separate process per plugin, speaking a protocol over stdin and stdout.**
* **E. Plugins compiled into the binary.**

## Decision Outcome

Chosen option: **A**, because the interface stays entirely Epiak's (one contract, one kit, one
dependency), while the hard parts that Extism already got right (memory accounting, the HTTP host
function with its allow-list, the response cap) are taken from code that works instead of rewritten.

### How a plugin runs

- A plugin is **one WebAssembly module** (a WASI preview 1 reactor) run inside the server, never a
  separate process. The runtime is **wazero** (`github.com/tetratelabs/wazero`, Apache-2.0, pure
  Go, no cgo), so the single static binary of ADR-0002 holds.
- Each plugin gets its **own wazero runtime**, which is where wazero sets a memory limit; the
  compilation cache is shared. Limits, all changeable by the administrator per plugin:
  - **memory ceiling**: default **64 MiB**, at most **256 MiB**
    (`RuntimeConfig.WithMemoryLimitPages`);
  - **time limit per call**: default **30 s**; the call runs under a context deadline with
    `WithCloseOnContextDone(true)`, and a call past it is stopped and counts as a failure;
  - **discovery interval**: default **60 s**, the interval of the Proxmox VE reader today.
- **No files, no environment, no network of its own.** The WASI imports are wazero's
  `wasi_snapshot_preview1` with no preopened directory, no environment variables and no arguments;
  clock and random are real. stdout and stderr go to Epiak's log, at most 64 KiB per call. WASI
  preview 1 has no sockets, so the only way out is the HTTP host function below.
- **HTTP through Epiak only**, by the host function `epiak.http`:
  - only to the hosts the plugin declared in `describe` and the administrator approved on
    activation; anything else is refused before a connection is opened;
  - redirects are followed only to approved hosts;
  - answers are capped at **4 MiB** by default (changeable up to 16 MiB);
  - each request ends when the call's time limit does;
  - TLS verification uses the system roots, or a fingerprint the administrator pinned in the
    plugin's settings, as the Proxmox VE reader does today.
- **Server only** at first. Plugins on the agent (Docker, Podman) come later with their own decision
  on distributing modules to agents.

### Code adapted from Extism

- The memory accounting, the HTTP host function with its allow-list and the response cap are adapted
  from Extism's Go SDK (`github.com/extism/go-sdk`, BSD-3-Clause, allowed by ADR-0006). Adapted
  files keep Extism's copyright notice in their header, and `NOTICE` names Extism.
- Extism is **not a dependency** and not part of the contract: no Extism ABI, no Extism kit. A plugin
  written with an Extism kit does not load.
- The code lives in `internal/plugin`, the only package that imports wazero, a boundary enforced in
  CI as ADR-0004 does for the storage engine.

### The Go kit

- Plugins are written in **Go**, with the project's kit, the only one the project documents and
  tests. It is a separate Go module in the repository (`pluginkit/`,
  `github.com/rbferreira/epiak/pluginkit`), so a plugin author does not pull the server.
- A plugin is built with the **standard Go toolchain**, Go 1.24 or later:
  `GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o name.wasm`. Exports use
  `//go:wasmexport`; the kit hides the interface below behind three ordinary Go functions. No TinyGo.
- The guide is written for people and for AI assistants: one page with the contract, a complete
  example plugin, and how to test it locally against Epiak's host functions (the kit ships a test
  harness that runs the module on wazero with the same limits).
- Proxmox VE and Coolify are rewritten as plugins with this kit, which is how the kit is proven.

### The interface, `epiak.plugin/v1`

Exports of the module (all JSON in and out; the kit writes them):

| Export | Signature | Required |
|---|---|---|
| `_initialize` | `() → ()` | yes (Go writes it; Epiak calls it once) |
| `epiak_abi` | `() → i32`, returns `1` | yes |
| `epiak_alloc` | `(size i32) → i32` | yes |
| `describe` | `() → i64` | yes |
| `test` | `(ptr i32, len i32) → i64` | **no** |
| `discover` | `(ptr i32, len i32) → i64` | yes |

An `i64` result packs the pointer and length of a JSON answer in the module's memory
(`ptr << 32 | len`). Epiak writes the input with `epiak_alloc` and reads the answer back.

Imports from the module `epiak`: `http(ptr i32, len i32) → i64` (a JSON request, a JSON answer) and
`log(level i32, ptr i32, len i32)`.

The JSON shapes are a JSON Schema in the repository (`docs/plugins/epiak.plugin.v1.schema.json`),
part of the public API (Principle III):

- `describe` → `{abi: "epiak.plugin/v1", name, version, title, settings: [{key, type, label,
  required}], hosts: [setting keys whose host the plugin reaches]}`. Setting types: `string`,
  `secret`, `url`, `fingerprint`, `int`, `bool`.
- `test(settings)` → `{ok: true}` or `{ok: false, error: {code, message}}`. **Optional**: when a
  plugin has no `test`, the Test button runs `discover` and shows the objects it returned, or the
  error.
- `discover(settings)` → `{objects: [...]}`. An object carries:
  - `id`: stable across runs within one plugin instance;
  - `kind`: `node`, `guest`, `container`, `application`, `service` or `device` (a client a network
    controller sees, with optional `vlan`, `switch` and `port`; ADR-0018);
  - `name`, `state` (`up`, `down`, `stopped`, `unknown`);
  - `parent`: the `id` of the node a guest runs on, or the server an application runs on;
  - `addresses`, `labels`;
  - `identifiers`: `mac`, `machine-id`, `hostname`, and plugin-namespaced keys such as
    `proxmox.vmid`;
  - `metrics`: optional, in the Prometheus exposition format (ADR-0010, Principle IV).
- Epiak turns objects into hosts, checks and dependencies as the Proxmox VE reader does today, so
  incidents, impacts and release times work without knowing the source. A failing or slow plugin
  becomes an incident of its own (the plugin), as an unreachable Proxmox VE cluster is today.

### Official and unofficial plugins

- Official plugins are **signed with the project's Ed25519 key**; the public key is in the binary.
  Anything unsigned, or signed by another key, is unofficial: before it is activated, and on its page,
  Epiak says it is someone else's code that the project did not review. No setting hides this.
- An official plugin can be updated without a new Epiak release: the signature, not the binary, says
  it is official. Rotating the project key needs a release.
- **Update check**, a setting off by default (reaching the internet is the administrator's choice,
  Principle VI). When on, Epiak looks once a day at the project's GitHub releases for a newer signed
  version of each **installed official** plugin and shows *New version available* on its page.
  Nothing changes until an administrator clicks Update: Epiak then downloads the module, checks the
  signature, runs `describe`, and swaps it in, keeping the previous version to roll back to. A
  plugin whose new version asks for more hosts or credentials goes back through activation. Checking,
  updating and rolling back are audited. Official plugins also ship inside every Epiak release, and a
  signed module can always be uploaded by hand.
- **Only an administrator** installs, configures and activates a plugin, by **uploading it in
  Settings › Plugins** or by placing it in the **`plugins/` folder** of the data directory. Official
  plugins ship installed and switched off.
- Before activating, the screen shows what the plugin asks for: the hosts it will reach and the
  credentials it needs. Installing, activating, configuring and removing are audited; the plugin's
  secrets are sealed like every other secret (ADR-0007).

### One object from several sources (issue #115)

- Every source of a host carries identifiers: plugins through `identifiers`; the agent reports its
  `machine-id`, hostname and MAC addresses; a host added by hand has its name and address.
- When **name and address are both equal**, Epiak links the sources by itself and audits it. This
  keeps what the built-in readers do today for the common case (the lab's `coolify` and `pve2`
  hosts were adopted this way).
- Any other match is only **suggested**: a strong identifier equal (`machine-id`, a MAC address,
  `proxmox.vmid` within one cluster) or the name alone equal. Suggestions appear on the host page
  and in a *Suggested matches* list, and nothing is linked until an administrator confirms.
- Linking, by itself or confirmed, joins the sources in one host; the host keeps every source's view, checks and history (a guest with an agent keeps both, as
  spec 005 already does). A link can be undone, which splits the host back. Both are audited.
- A MAC address shared by two objects (a cloned VM) never produces a suggestion on its own.
- Links that exist on upgrade stay: hosts the built-in readers already adopted keep their sources.

### Non-goals

- **Actions.** A plugin reads; it never starts, stops or changes what it sees. Acting belongs to the
  remediation decision, under Principle VI.
- **Plugins on the agent**, and discovery that needs raw sockets or programs.
- **Kits in other languages**, and any promise to load modules written for Extism or another ABI.
- **A remote catalog** to browse or install new plugins from. The update check only covers official
  plugins already installed, and never installs by itself.

### Consequences

* Good, because a plugin cannot take more than its share, reach what was not approved, or read the
  disk, whoever wrote it.
* Good, because the contract and the kit are the project's, in one language, small enough for an AI
  assistant to implement from one page.
* Good, because the risky parts are adapted from a runtime that already works, not written fresh.
* Bad, because the adapted code is now Epiak's to maintain; fixes in Extism do not arrive by
  themselves.
* Bad, because only Go plugins are supported; someone writing in Rust or JavaScript has to target the
  interface by hand, with no kit and no promise.
* Bad, because a Go module built for WASI weighs a few megabytes and its runtime needs more memory
  than TinyGo's; the default ceiling of 64 MiB has to be confirmed by the benchmark.
* Bad, because a WebAssembly plugin cannot open raw sockets or run programs: discovery that needs
  them (a Docker socket, SNMP) waits for agent plugins or for a host function added on purpose.
* Bad, because moving the Proxmox VE and Coolify readers behind the contract rewrites working code;
  the spec requires them to behave the same, with the scenarios of specs 005 and 012 as their tests.
* Bad, because a guest that matches an existing host by name only, or by address only, now waits
  for a confirmation the built-in reader did not ask for (it adopted on either alone).
* Bad, because the update check is a new outbound call to GitHub; it is off by default and audited.
* Follow-ups, in order:
  1. The plugins spec: `internal/plugin` (runtime, limits, HTTP host function), Settings › Plugins,
     the schema, the kit and its guide, signing in the release pipeline.
  2. Proxmox VE as a plugin, replacing the built-in reader once it passes spec 005's scenarios.
  3. Coolify as a plugin, the same way against spec 012.
  4. The matching of #115 (identifiers from the agent, suggestions, confirm and undo).
  5. Docker, Podman, Kubernetes and XCP-ng, each its own spec; Docker and Podman wait for the
     agent-plugin decision.

### Confirmation

- Tests:
  - a plugin over its memory ceiling or its time limit is stopped and the server goes on;
  - a request to a host not approved, or a redirect to one, is refused;
  - an answer over the cap is cut and the call fails;
  - a module with no `epiak_abi`, or built with an Extism kit, is refused on upload with the reason;
  - an unsigned plugin always shows the disclaimer;
  - a plugin without `test` is tested through `discover`;
  - Proxmox VE as a plugin passes spec 005's cluster scenarios against `bench/pvesim`;
  - two sources with equal name and address are linked by themselves, with an audit entry;
  - two sources with one `machine-id` produce a suggestion and no link until it is confirmed; a MAC
    shared by two VMs produces none;
  - with the update check off, Epiak makes no request to GitHub; with it on, an update with a bad
    signature is refused and the installed version stays.
- CI fails if a package other than `internal/plugin` imports wazero.
- The ADR-0011 benchmark with the Proxmox VE plugin instead of the built-in reader stays within the
  budget on the standard and small profiles.

## Pros and Cons of the Options

### A. wazero, own interface, Extism's code adapted

* Good, because one dependency, and the interface is entirely Epiak's.
* Good, because memory, HTTP allow-list and response cap start from code that works.
* Bad, because the adapted code is maintained here from then on.

### B. Extism's SDK in the server, Epiak's kit over Extism's

* Good, because the least code of Epiak's own.
* Bad, because Extism's ABI stays inside the contract: a project outside Epiak's control defines how
  plugins are written, and plugins from Extism kits in other languages would half-work. The
  maintainer rejected this as a patchwork (2026-11-15).

### C. wazero, own interface from scratch

* Good, because nothing borrowed.
* Bad, because Epiak would write the memory accounting and the HTTP allow-list from nothing, which is
  where most of the work and the risk are.

### D. A process per plugin

* Good, because any language and any library, and debugging is ordinary.
* Bad, because nothing bounds the memory and CPU of a process without cgroups the server may not
  have; the maintainer rejected it for this reason (2026-10-28).

### E. Compiled in

* Good, because nothing new to run or sign.
* Bad, because nobody but the project could write a plugin, which is the point of the request.

## More Information

- The maintainer's decisions of 2026-10-28: plugins written by anyone and run by Epiak; only an
  administrator installs and activates; a disclaimer on unofficial plugins; WebAssembly with limits
  rather than processes; official plugins signed; upload or folder; server only at first; Proxmox VE
  first and Coolify second; documentation written for people and for AI assistants.
- The maintainer's decisions of 2026-11-15 (review of the first draft, which proposed Extism's SDK
  and kits): wazero with Epiak's own interface, Extism's code adapted rather than depended on; Go only,
  standard toolchain; limits 64 MiB, 30 s, 60 s; Ed25519 with the key in the binary; a third function
  `test`, optional; #115 decided here: name and address equal link by themselves, anything else waits
  for confirmation; an opt-in update check that tells the administrator about new official versions
  and updates on a click. Accepted the same day.
- 2026-11-15, with ADR-0018: the kind `device` added to `epiak.plugin/v1` for controller plugins
  (UniFi first), before any implementation of the contract.
