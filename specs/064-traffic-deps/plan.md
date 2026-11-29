# Implementation Plan: Dependencies Suggested From Traffic

**Branch**: `traffic-deps` | **Date**: 2026-11-15 | **Spec**: [spec.md](spec.md)

## Summary

`internal/agent/netconn` reads `/proc/net/tcp{,6}`, windows and reports pairs; `agentproto`
gets `Connection` and `Results.Connections` (additive); `agentsrv` hands them to a callback;
`internal/trafficdeps` keeps them, maps them to hosts, filters and stores dismissals; `internal/api`
serves three routes; the host page renders the suggestion next to the other suggestions.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light agent (ADR-0008) | Outbound-only: one more result in the existing `results` post; reads files, listens to nothing |
| III. API first | The three routes are the only path; the screen uses them |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | en and pt-BR texts, guide twin |

## Decisions

- **In-memory observations.** They refill within 10 minutes; a table would need pruning for no gain.
- **Accept goes through `inventory.UpdateHost`**, so validation and the cycle refusal are the host
  edit's own; the route only builds the new `depends_on`.
- **Old agents / new server and the reverse**: unknown JSON fields are ignored by both sides.

## Files

`internal/agentproto/agentproto.go`, `internal/agent/netconn/`, `cmd/epiak-agent/main.go` (one
goroutine), `internal/agentsrv/agents.go` (+ Config callback), `internal/trafficdeps/`,
`internal/api/traffic.go`, `cmd/epiak/main.go`, `internal/db/migrations/0032_traffic_deps.sql`,
`routes/HostTraffic.tsx` + `Host.tsx`, `screens.json`, locales, `docs/guide/` (+ pt-BR),
`docs/backlog.md`, `contracts/rest-api.yaml`.
