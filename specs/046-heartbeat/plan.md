# Plan: External Heartbeat

**Spec**: `specs/046-heartbeat/spec.md`

## Shape

- `internal/db/migrations/0024_heartbeat.sql`: three additive columns on `settings`.
- `internal/settings`: three fields in `Settings`, `Get`/`UpdateTx`, `Validate` (interval range,
  URL rules, enabled needs a URL).
- `internal/incident/engine.go`: `Run` records its tick time; `Alive(now)` is true within 30 s.
- `internal/heartbeat` (new): `Sender` with `Run(ctx)` (five-second loop), `Send(ctx, url)`,
  `Status()`. Uses the injected clock and an `http.Client` with a 10 s timeout. Logs scheme and
  host only.
- `internal/api/settings.go`: PATCH accepts the three fields; `api/heartbeat.go` (new) registers
  `POST /settings/heartbeat/test`; `api/status.go` adds `heartbeat` to `GET /status`.
- `internal/configio`: export (URL through `secrets.RedactURL`) and import of the three keys.
- `cmd/epiak/main.go`: construct the sender, start it with the monitoring goroutines.
- `web/app/src/routes/settings/Server.tsx`: a Heartbeat section (switch, URL, interval, last
  result, *Send now*), using `SettingsFrame`/`SaveBar`; texts in both catalogs.
- Docs: `docs/guide/` and `pt-BR/`; `docs/backlog.md`.

## Tests

- `internal/settings`: validation table (interval bounds, URL schemes, credentials, enabled
  without URL); round-trip through the store.
- `internal/incident`: `Alive` with the fake clock (tick within and beyond 30 s).
- `internal/heartbeat`: fake clock and `httptest` server: off sends nothing; on sends every
  interval; engine not alive sends nothing; 2xx and non-2xx and refused connection recorded; no
  URL in the error or the log; *Send now* works while off.
- `internal/configio`: export redacts, import keeps the keys when absent.
- `internal/api`: contract test picks up `specs/046-heartbeat/contracts/rest-api.yaml`.
