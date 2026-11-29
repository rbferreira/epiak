# Implementation Plan: YAML Editor of the Whole Configuration

**Spec**: [spec.md](spec.md)

## Approach

Mostly a screen. The API (`internal/api/config.go`: export, import preview, import apply) and the
core (`internal/configio`: `Export`, `Preview`, `Apply`) are unchanged. The screen:

- loads `GET /config/export` as text (`getText`) into a textarea;
- sends the textarea's text to `POST /config/import/preview` and keeps that text with the returned
  `diff_hash`;
- applies the kept text with the hash through `POST /config/import/apply`.

The diff rendering moves from `ConfigFile.tsx` into `ConfigDiff.tsx` so both screens show the same
list. `ConfigFile.tsx` keeps its file input and behaviour.

## Files

- `web/app/src/routes/settings/YamlConfig.tsx` (new): the screen.
- `web/app/src/routes/settings/ConfigDiff.tsx` (new): `Diff` type and `DiffView`, moved from
  `ConfigFile.tsx`.
- `web/app/src/routes/settings/ConfigFile.tsx`: uses `DiffView`; no behaviour change.
- `web/app/src/routes/settings/yamlError.ts` (new): reads a line number from the server's error
  detail (`line N`); pure, tested.
- `web/app/src/routes/settings/sections.ts`: the `yaml` section, admin, group `advanced`; `groups`
  gains `advanced`.
- `web/app/src/routes/settings/sections.test.ts`: expects the new group.
- `web/app/src/App.tsx`: lazy route `/settings/yaml`.
- `web/app/src/locales/en.json`, `pt-BR.json`: `settings.area.yaml.*`, `settings.group.advanced`,
  `config.yaml_*`.
- `internal/configio/configio_test.go`: a test that a syntax error and an unknown field report a
  line (the screen depends on it).
- `docs/guide/configuration-files.md` and `docs/guide/pt-BR/configuration-files.md`: a section on
  editing in the UI.
- `docs/backlog.md`: #84 moved to Done.

## Not changed

- No route, no contract (`specs/*/contracts/rest-api.yaml`), no migration.
- `web/app/src/api/screens.json`: the writes stay mapped to `ConfigFile.tsx`, which still sends them.

## Checks

- `go test ./internal/configio/...` and `./internal/api/...` on the lab (the screens and contract
  tests).
- `web/app`: lint, vitest on the touched files, build, check.
- Orchestrator: Playwright on `/settings/yaml` (not run here).
