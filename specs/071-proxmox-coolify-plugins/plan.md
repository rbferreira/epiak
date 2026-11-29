# Plan: Proxmox VE and Coolify as Plugins

**Input**: [spec.md](spec.md); ADR-0017; specs 005, 012, 067.

## Layout

- `plugins/go.mod` (module `github.com/rbferreira/epiak/plugins`, `replace` of the kit), `plugins/go.sum`.
- `plugins/proxmox/` `main.go` (describe, test, discover), `read.go` (the API shapes, address picking,
  the state rules), `main_test.go` (native tests against a fake of the API).
- `plugins/coolify/` the same: `main.go`, `read.go`, `main_test.go`.
- `internal/plugin/plugintest`: `Official(t, name)` builds `plugins/<name>`.
- `cmd/epiak/officialplugins_test.go`: the proof. Builds `bench/pvesim` and starts it as a process (its
  own certificate, its control address); starts `bench/coolifysim/sim` in process; loads each plugin
  into `internal/plugin` with the limits of ADR-0017; runs the built-in reader against the same
  simulator; compares members, then compares the hosts `SyncPlugin` and `SyncProxmox`/`SyncCoolify` make.
- `Makefile`: `plugins` builds the modules to `bin/plugins/`; `check` runs it.
- `docs/plugins/guide.md` and `pt-BR`: a section pointing to both.

## Decisions

- **The state rules** are copied from `proxmoxSync` and `coolifySync` into the plugins as the
  mapping from what the API says to `up`, `down`, `stopped`, `unknown`, and the test restates the
  built-in rule independently (from the `Snapshot`, as the sync hooks read it) so that a drift in
  either side fails.
- **The built-in reader is the oracle**: `proxmox.Client.Read` and `coolify.Client.Read` against the
  same simulator, then `inventory.ProxmoxMembers` / `CoolifyMembers`. The plugin's objects are turned
  into `PluginMember`s by the server's own `pluginMembers`.
- **Scenarios** are spec 005's (adoption of the benchmark's hosts, migration, node offline, stopped
  guests) through `pvesim`'s control address, and spec 012's five (`healthy`, `app-exits`,
  `server-unreachable`, `api-down`, `unauthorized`) through `sim.Scenario`.
- **TLS**: pvesim serves a self-signed certificate; the plugin is called with its fingerprint and
  the host pins it. Wrong fingerprint and no fingerprint are tested to fail.
- No migration, no API route, no screen: nothing here is a user-visible feature of the server.
