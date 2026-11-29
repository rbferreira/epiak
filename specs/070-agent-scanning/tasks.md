# Tasks: Scanning From the Agent

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Shared probing code

- [x] T001 `internal/netscan`: move the scanner, pacer, network, names, neighbors and ICMP echo; aliases in `discovery`; `probe` uses the echo; existing tests green
- [x] T002 Tests in `netscan`: pacer, messages, ARP, neighbors, rate against a fake network

## Phase 2: Protocol and agent

- [x] T003 `agentproto/scan.go`: request, report, feature, limits
- [x] T004 `internal/agent/scan`: validation, scan, progress, refusals; tests (rate, caps, own-segment rule)
- [x] T005 Agent wiring: feature header, request handler
- [x] T006 Memory of a /24 scan at Normal measured against the 25 MB limit

## Phase 3: Server

- [x] T007 Migration `0038`; store: range `scan_from`, device `scanned_by`, skip record; `agents.can_scan`
- [x] T008 `agentsrv`: remember the feature, `CanScan`, `RunScan`, results routing; tests
- [x] T009 Manager: per-agent queues, offline skip, never server-scanned; tests
- [x] T010 API: `GET /discovery/agents`, range fields, audit; contract; tests
- [x] T011 configio round trip; wiring in `cmd/epiak`

## Phase 4: UI and docs

- [x] T012 Settings › Discovery: Scan from, offered agents and reasons, skip notice
- [x] T013 Found: "scanned by"
- [x] T014 Catalogs (server and UI), `screens.json`, audit labels
- [x] T015 Guide in both languages; backlog

## Phase 5: Verify

- [x] T016 Build, tests, lint, checkdeps on the lab
