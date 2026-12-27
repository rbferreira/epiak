# Contract: the MCP endpoint

`POST /api/v1/mcp` on the server's own address and TLS. Model Context Protocol, Streamable HTTP
transport, JSON-RPC 2.0. Every response is `Content-Type: application/json`; the server opens no
event stream and keeps no session (no `Mcp-Session-Id`). `GET` answers 405. Research R10.

## Authentication and switch

- `Authorization: Bearer <API token>`; a session cookie or panel is refused (HTTP 401
  `token_required`).
- `mcp_enabled` off: HTTP 403 with the API error `mcp_disabled` ("An administrator must switch the
  MCP server on in Settings › AI").
- A token whose owner must change their password, or is disabled, is refused as in the API.

## Methods

| Method | Answer |
|---|---|
| `initialize` | `protocolVersion`: the client's when it is one of `2025-11-25`, `2025-06-18`, `2025-03-26`, else `2025-11-25`; `capabilities: {tools: {listChanged: false}}`; `serverInfo: {name: "epiak", version}`; `instructions`: one paragraph saying what Epiak is and that writes to knowledge are drafts |
| `notifications/initialized` | HTTP 202, no body |
| `ping` | `{}` |
| `tools/list` | the tools this token may call (below); no pagination |
| `tools/call` | the tool's result as one `text` content holding the API's JSON answer; an API error becomes `isError: true` with the translated message and code |
| anything else | JSON-RPC error -32601 |

A batch (JSON array) is refused with -32600: the transport's current versions dropped batching.

## Tools

Each tool calls one public API route with the client's own `Authorization` header, in process; the
API's permission, limits, validation and audit apply unchanged. "Needs" is the API's requirement.

| Tool | Input | Route | Needs |
|---|---|---|---|
| `get_status` | — | `GET /overview` | read |
| `list_incidents` | `state?` (open, resolved, all; all when a time is given), `object?` (a host's key brings everything on it, #464), `since?`, `until?`, `limit?` (≤200) | `GET /incidents` | read |
| `get_incident` | `id` | `GET /incidents/{id}` | read |
| `get_incident_context` | `id`, `format?` (json, markdown) | `GET /context/incidents/{id}` | read |
| `list_hosts` | — | `GET /hosts` | read |
| `get_host` | `name` | `GET /hosts/{name}` | read |
| `list_checks` | `host?` | `GET /checks` | read |
| `list_maintenance` | `object?` | `GET /maintenance`, narrowed to one object (spec 113) | read |
| `list_outages` | `since?`, `until?` | `GET /outages`: the possible power cuts and the hosts that went down (spec 119) | read |
| `query_metrics` | `query`, `time?` or `start`+`end`+`step` | `GET /prometheus/api/v1/query` or `GET /prometheus/api/v1/query_range` (the Prometheus API, mounted apart from `/api/v1`; ADR-0010 limits) | read |
| `get_insights` | `from?`, `to?`, `label?` | `GET /insights` | read |
| `search_knowledge` | `q` (every word; any word when no entry has all, #464), `type?`, `subject?`, `limit?` (≤50) | `GET /knowledge` | read |
| `get_knowledge_entry` | `id` | `GET /knowledge/{id}` | read |
| `create_knowledge_draft` | `type`, `title`, `body?`, `fields?`, `subjects`, `incidents?`, `model?` | `POST /knowledge` (always a draft for a token) | operate, read-write token |
| `acknowledge_incident` | `id` | `POST /incidents/{id}/ack` | operate, read-write token |
| `start_maintenance` | `object`, `minutes` (1 to 10080), `reason?` | `POST /maintenance` (once, now until now + minutes) | operate, read-write token |
| `end_maintenance` | `id` | `PATCH /maintenance/{id}` with `active: false` for a one-time window or a switch, which ends it now and keeps it on record as the screens do (spec 113; it was a `DELETE` before); refuses a recurring window with `maintenance_recurring` | operate, read-write token |
| `set_on_demand` | `host`, `on` | `PATCH /hosts/{name}` with `stopped_normal` (spec 113) | admin, read-write token |

`tools/list` leaves out the last five for a read token or an owner who may not operate (FR-030).
Tool descriptions are in English; the API answers in the token owner's language.

## Tests

- Every tool's route exists in the API's registered routes; every writing tool's route has a screen
  (spec 006's screens map).
- The JSON a tool returns equals the API's answer to the same request with the same token.
- A read token lists 11 tools and is refused on `acknowledge_incident` (`isError`, code `forbidden`);
  an operator's read-write token acknowledges, and the audit entry names the token.
