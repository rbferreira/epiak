# Implementation Plan: Scanning From the Agent

**Branch**: `agent-scan` | **Date**: 2026-11-16 | **Spec**: [spec.md](spec.md)

## Summary

The probing code of discovery (the scanner, the pacer, ICMP echo, TCP connect, neighbor table, reverse
DNS, mDNS, NetBIOS) moves to a new package, `internal/netscan`, that imports only the standard
library, `golang.org/x/{net,sys}` and `internal/clock`. `internal/discovery` keeps its names as
aliases, so its API and tests are unchanged. The agent gets `internal/agent/scan`, a runner like
`diagnose`: it takes a `scan` request, validates it, scans, and reports progress and the devices in
`Results.Scan`. The server's `agentsrv` sends the request to agents that announced the `scan` feature
and waits for the report; `discovery.Manager` keeps one queue per agent and skips a scan whose agent
is offline.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| I. Light on the host | The agent's scan keeps within its 25 MB; measured |
| III. API first | One new read route; the range routes gain fields |
| VI. Nothing runs unasked | An agent scans only when an administrator clicked or enabled the schedule |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Texts in English and Brazilian Portuguese; guide in both |

## What moves

From `internal/discovery` to `internal/netscan`: `Scanner`, `Found`, `Network`, `Reply`, `RealNetwork`,
`Identifier` (MDNS, NetBIOS), `Pace` with the three paces, the pacer, `ParseARP`, the mDNS and NetBIOS
messages, the netlink neighbor parser and the IPv6 neighbor read, and the name merge. From
`internal/probe` to `internal/netscan`: the ICMP echo itself (socket choice, CAP_NET_RAW raise, the
exchange), so the ping check and the scan send the same packet; `probe` keeps name resolution and the
words of its errors. What stays: ranges, ports, store, manager, rules, OUI, guesses, the neighbor
listener (`WatchNeighbors`).

## Decisions

- **One package, not two**: the echo is part of `netscan` so there is a single place that decides
  which socket to open.
- **Aliases in discovery** keep `discovery.Scanner{Net, Clock}` and friends as they are: the API, the
  manager and the tests of specs 065 and 066 are untouched.
- **Per-agent queues** in the manager: an agent's scan runs in its own goroutine, so a long server
  scan does not hold it back. Tests drive `RunNextAgent` synchronously, as they drive `RunNext`.
- **agentsrv waits for the report** (`RunScan`), the way `Uninstall` waits for its answer; the
  manager stores the devices, so `agentsrv` knows nothing of discovery.

## Files

`internal/netscan/*` (new), `internal/probe/ping.go`, `internal/discovery/*` (aliases, manager,
store), `internal/agentproto/scan.go` (+ `agentproto.go`), `internal/agent/scan` (new),
`internal/agent/conn/conn.go`, `cmd/epiak-agent/main.go`, `internal/agentsrv/*`,
`internal/api/discovery.go`, `internal/configio/discovery.go`, `cmd/epiak/main.go`, migration `0038`,
`web/app` (Discovery settings, Found), `locales/*.json`, `docs/guide/`, `docs/backlog.md`.
