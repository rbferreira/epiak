# Implementation Plan: Install

**Branch**: `install-docker` | **Date**: 2026-11-14 | **Spec**: [spec.md](spec.md)

## Summary

Packaging and documentation, no new behavior beyond one start flag: a multi-stage `Dockerfile`
(UI, Go, distroless static non-root), a `docker-compose.yaml`, `--agents-dir`, a reorganized install guide
in two languages, a README section and `INSTALL-WITH-AI.md`.

## Technical Context

- **Image**: `node:22` builds the UI; `golang:1.27.4` builds both agents, writes their checksums
  into `internal/agentdist/checksums.txt` and builds the server as `make release` does; the runtime
  is `gcr.io/distroless/static-debian12:nonroot`, with the agents at `/usr/share/epiak/agents`
  (`EPIAK_AGENTS_DIR`) and the data in the volume `/var/lib/epiak`.
- **Server**: `agentsDir` in `cmd/epiak/main.go` reads the flag, else `<data-dir>/agents`.
- **Docs**: the guide is organized by scenario with the systemd unit under Bare metal or VM; the
  settings table gains `--agents-dir`; the agent address (spec 011) is explained where agents are
  installed.
- **AI file**: addressed to the assistant, in steps: ask, build, install by scenario, verify,
  agent address, do-not list, hand-off.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | No new process or dependency; the image holds one binary and two agents |
| VI. Secure | No default password in Compose; passwords by environment or a 0600 file; non-root; no shell in the image |
| VIII. Written first | This spec, plan and tasks |
| IX. Global | The guide in English and Brazilian Portuguese |

## Decisions

- **Coolify without a domain** (spec, Assumption 3): the only path that keeps both the web
  interface and mutual-TLS agents on port 8443 without proxy passthrough.
- **Copy the agents by hand in a from-source install**: the alternative, fetching from a release,
  does not exist before v0.1.
