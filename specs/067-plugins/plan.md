# Plan: Plugins, the Host and the Go Kit

**Input**: [spec.md](spec.md); ADR-0017.

## Layout

- `internal/plugin/` (the only package that imports wazero)
  - `abi.go` the JSON shapes and their validation (`Describe`, `Object`, ...), `Inspect` (refuses a module with a reason).
  - `runtime.go` one wazero runtime per plugin: limits, instantiate per call, `epiak.log`, stdout/stderr cap.
  - `httphost.go` `epiak.http`: approval, redirects, cap, TLS (system roots or pinned fingerprint).
  - `sign.go`, `officialkey.go` Ed25519 verification, the embedded (empty) project key.
  - `store.go` table `plugins`, secrets sealed (ADR-0007), the `<data-dir>/plugins/` folder.
  - `manager.go` the loop per active plugin, `Status`, `Hooks{Sync, Report}`, `Key(name)`.
- `internal/inventory/plugin.go` `SyncPlugin`/`PreviewPlugin`, `PluginMember`, `PluginLink` (as `coolify.go`).
- `internal/db/migrations/0035_plugins.sql` the `plugins` table and the `plugin_*` columns of `hosts`.
- `internal/api/plugins.go`, `internal/configio/plugins.go`, `cmd/epiak/plugins.go` (sync hook), wiring in `main.go` and `monitoring.go`.
- `web/app/src/routes/settings/Plugins.tsx`, catalogs, `screens.json`, `sections.ts`.
- `pluginkit/` (module `github.com/rbferreira/epiak/pluginkit`): `kit.go` (ABI exports, Run), `http.go`, `log.go`, `harness/`, `template/`, `examples/jsonapi/`.
- `tools/signplugin/`, `docs/plugins/`, guide pages.

## Decisions kept from research

- Wazero v1.11.0; compiler engine on amd64/arm64, interpreter fallback is wazero's own.
- `epiak.http` allocates the answer in the plugin with `epiak_alloc` from inside the import
  (re-entrancy checked on Go 1.27 / wazero 1.11).
- The nested module `pluginkit/` is invisible to `./...` of the root module: build, vet, lint and
  the lab gate do not see it; it has its own `make pluginkit` target (build, vet, test of the kit).
- Test fixtures are Go sources under `internal/plugin/testdata/`, built to wasm at test time
  (`GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared`); skipped with a message when the toolchain
  is not there. No `.wasm` is committed.
