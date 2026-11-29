# Implementation Plan: Agent Address

**Branch**: `011-agent-address` | **Date**: 2026-11-03 | **Spec**: [spec.md](spec.md)

## Summary

One server setting, `agent_url`, and one change in how the install command picks its address:
agent address, else public address, else the request's host. The agent, the install script and
the enrollment protocol do not change: they already take the address from the command.

## Technical Context

- **Server**: Go, SQLite (ADR-0007). The settings row gains a column through migration
  `0009_agent_url.sql` (`ALTER TABLE settings ADD COLUMN agent_url TEXT NOT NULL DEFAULT ''`),
  as every earlier setting did.
- **API**: `GET`/`PATCH /api/v1/settings` carry `agent_url` like `public_url` (string, empty
  allowed). A refused value answers 400 with the settings' usual choice error, naming what is
  allowed. No new route, so `screens.json` does not change.
- **Install command**: `serverURL` in `internal/api/agents.go` is the only place the command's
  address is chosen; it reads `AgentURL` first. Nothing else calls it, so links for people keep
  reading `PublicURL` (FR-004) without a change.
- **UI**: the Server screen's field list is data; the field is one entry in the `address` group,
  with a label, an example and a hint in both catalogs.
- **Configuration file**: `configio` exports and imports `agent_url` beside `public_url`.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | One text column; no new process, request or dependency |
| III. API first | Settable through the settings API, on the Server screen, and in the file |
| V. Simple outside | Empty by default; nobody without a proxy sees a difference |
| VI. Secure | `https://` only; the pin and mutual TLS stay as ADR-0008 has them |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Label and hint in English and Brazilian Portuguese; guide in both |

## Decisions

- **Fallback order** agent address → public address → request's host keeps every existing
  installation's command unchanged (SC-002).
- **`https://` only, no path**: the agent and the script append `/install.sh` and
  `/agent/v1/...` to the address and speak TLS only, so an `http://` address or a path could only
  produce a command that fails. The public address keeps allowing `http://` for links.
- **No reachability test on save**: a server cannot always reach its own address (no NAT
  loopback, a firewall in between), so a failed test would refuse a correct value. The hint and
  the guide carry the rule instead.

## Project Structure

```text
internal/db/migrations/0009_agent_url.sql
internal/settings/settings.go, settings_test.go   # field, validation, read and write
internal/api/settings.go                          # PATCH field
internal/api/agents.go, agents_test.go            # the address of the command
internal/configio/configio.go                     # export and import
web/app/src/routes/settings/Server.tsx            # the field
web/app/src/locales/{en,pt-BR}.json               # label and hint
docs/guide/agent.md, docs/guide/pt-BR/agent.md    # when to set it; the curl error
docs/backlog.md                                   # the item done
```
