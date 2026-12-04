# Data Model: Configuration Screens

No new stored entity and no migration: every screen edits objects of specs 001 to 005 and 009
through the API. What this spec adds lives in the browser only.

## Screen coverage map (`web/app/src/api/screens.json`)

| Field | Rule |
|---|---|
| key | a write route as `API.Routes()` has it without the prefix: `"PATCH /hosts/{name}"` |
| value | the path of the screen's source file under `web/app/src/`, which MUST contain the route's static path; a screen that sends the write through a component it shares with another screen is `screen.tsx + shared.tsx`, the screen naming the route and the pair sending it |

Every write route MUST have a key; every key MUST be a registered route (R2).

## Form draft (per open form)

| Field | Rule |
|---|---|
| loaded | the object as read, with its `version` |
| draft | the values being edited |
| dirty | draft differs from loaded; leaving asks first (R4) |
| errors | field → message from the API's `code` and `params`; the rest on the save button |
| conflict | on 409 `version_conflict`, the current object read again; the panel lists fields where current ≠ loaded (R5) |

Secret fields hold only `has_secret` and, when replaced, the typed value; an empty replacement
removes the secret (R6).

## Bulk run (per bulk action)

| Field | Rule |
|---|---|
| action | add label `key=value`, remove label `key`, or a maintenance window body |
| objects | the selected hosts (labels, maintenance) or checks (maintenance) |
| done, failed | per object; failed carries the API's message; at most four calls at once (R7) |

## Maintenance preview (response of `POST /maintenance/preview`)

| Field | Rule |
|---|---|
| runs | `{starts_at, ends_at}` in the server's time zone: the next five, and every run in the next 31 days (at most 64) |

## Certificate check (response of `POST /tls/check`)

The same shape as `GET /tls`: names, issuer, not before, not after, SHA-256 fingerprint.
