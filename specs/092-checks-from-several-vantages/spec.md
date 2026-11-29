# Feature Specification: Checks from several vantages

**Feature Branch**: `vantage`

**Created**: 2026-11-29

**Status**: Parts 1, 2 and 3 built and tested on the lab; nothing run on a real machine yet (T040)

**Input**: The maintainer's decision of 2026-11-29 to build checks that run from several agents and
combine their verdicts ("down when all fail / when any fails"), the last of the ideas compared with
a rival product (ideas only, no code or text), after the design study of the same day (core
comparison, section E.4), checked against the code.

**Decisions this spec builds on**: [ADR-0021](../../docs/decisions/0021-run-checks-from-agents-that-allow-it-on-the-host.md)
(written for this spec: the host file, the bounds, the rule, one incident on the check), ADR-0005
(incidents), ADR-0008 (the agent; host-side files), ADR-0011 (the agent's budget), spec 002
(checks), spec 014 (recovery confirmation), spec 019 (`vantage_hosts`), spec 059 and 070 (features
announced in `Epiak-Agent-Features`; work the server sends an agent), spec 081 (`Epiak-Agent-Collectors`,
additive protocol changes), DESIGN.md.

## What is wrong today

1. A check that fails from the server says nothing about where the problem is: the service, or the
   path from the server. `vantage_hosts` (spec 019) covers only the server's own uplink.
2. A service inside a segment the server cannot reach (a database VLAN, a site behind NAT) cannot be
   checked at all, unless someone writes a local check script on a host there.
3. A public site checked only from home is down whenever home's line is down.

## User stories

### US1: Tell a dead service from a dead path (P1)

An administrator has an HTTPS check of `shop.example.com` run from the server and from the agent of
`edge` (a host in another site), with the rule **all**. The link between the server and the site
breaks: the server's run fails, `edge`'s passes. The check stays **up**; its page shows the server's
row red ("down from Epiak") and `edge`'s green, and no incident opens for the shop. When the shop
itself stops, both rows fail and **one incident** opens on the check: "down from Epiak and edge (2 of
2)".

**Acceptance**:
1. With rule `all`, one failing vantage of two opens nothing; both failing opens one incident on the
   check.
2. With rule `any`, one failing vantage opens the incident, and its reason names it.
3. An agent that disconnects makes its row **unknown**, and the check is judged on the others; with
   no vantage left that knows, the check is unknown and an open incident stays open.

### US2: Check an internal service from the segment it lives in (P1)

`db1` is in a VLAN the server cannot route to. The host `app1` in that VLAN has an agent. Root on
`app1` writes `/etc/epiak/vantage.yaml` allowing `192.0.2.0/24`, port `5432`, kind `tcp`. In the
check editor, the administrator creates a TCP check of `192.0.2.10:5432`, unticks **Epiak server**
and ticks `app1`, which the editor lists with "allows tcp to 192.0.2.0/24, port 5432". The check
runs from `app1` only; the server never connects to `192.0.2.10`.

**Acceptance**:
1. An agent whose host has no file, an ignored file, or an older agent is listed disabled with the
   reason, and the server refuses it through the API.
2. A target the agent's scope does not cover shows a warning in the editor before saving; the agent
   refuses the runs and the row says "outside what app1 allows".
3. The agent connects only inside its scope: a check of `127.0.0.1`, of `169.254.169.254`, or of a
   name that resolves outside the scope is refused by the agent without a connection.

### US3: A public site checked from home and from a VPS (P2)

A homelab owner checks `blog.example.com` from the server at home and from an agent on a small VPS,
whose file allows `0.0.0.0/0`, ports 80 and 443, kinds `http` and `tls`. Rule `all`: home's line
going down is the gateway's incident (spec 019), not the blog's. Each vantage's latency is on the
check page as its own row with its own strip.

### US4: Nothing changes for what exists (P1)

After an upgrade, every check runs from the server alone, exactly as before: same series, same
incidents, same availability. An agent that is not updated is never sent a job. A server not
updated ignores an updated agent's new report.

## Requirements

### Part 1: the probe in the agent, the host file, the wire

- **FR-001** The probe's input types (`Params`, the check kinds, the speed default) move to a leaf
  package, `internal/checkparams`, that imports only the standard library; `internal/inventory`
  keeps them as aliases, so nothing else changes. `internal/probe` no longer imports
  `internal/inventory`. `go list -deps ./cmd/epiak-agent` lists neither `modernc.org/sqlite` nor
  `internal/inventory`; `tools/checkdeps` enforces it.
- **FR-002** `internal/probe` accepts a **guard**: how a probe resolves and connects. The server's
  checks use none (unchanged); the agent's use one that checks every address before connecting,
  connects to the address it checked, refuses proxies, and limits redirects to 3.
- **FR-003** The host file `/etc/epiak/vantage.yaml` (ADR-0021) is parsed strictly: unknown keys,
  a malformed range, an empty `targets`, an unknown kind, `speed`, `runs_per_minute` outside 1..600
  each make the file **ignored** with a reason code. A file or directory writable by anyone but
  root, or not a regular file, is ignored as `actions.d` files are. Absent file: off.
- **FR-004** The agent's runner refuses, with a reason code and without connecting: a kind not
  allowed; a target outside the scope (by name or by resolved address); loopback, link-local and
  metadata addresses unless allowed; the unspecified address, multicast and broadcast always; a
  port not listed; a secret, an HTTP method other than GET/HEAD, a custom header or a body, or a
  content expectation, each unless allowed; a run past `runs_per_minute` or past 4 at once. A
  timeout above 30 s is cut to 30 s.
- **FR-005** A result carries the state (`up`, `down`, `refused`), the duration, a reason code from
  a closed list with only numeric or date parameters, and for a certificate its expiry. No response
  text, no DNS answer, no system error text.
- **FR-006** Protocol, additive: the feature `probe` in `Epiak-Agent-Features`; the request type
  `probe` with `Request.Probe` (one run: id, check, kind, parameters, secret, timeout); the report
  `Results.Probes` beside `Results.Checks`; the policy `Results.ProbePolicy`, sent after connecting
  and when the file changes (`nil`: unchanged). An agent without the feature is never sent the
  request; an agent ignores a request it cannot read; a server from before ignores both fields.
- **FR-007** The agent logs a refused run with its id, the check's number and the reason code,
  never the parameters or the secret.

### Part 2: the server

- **FR-010** A check has `vantages` (`"server"` and/or `"agent:<host>"`, at least one) and
  `vantage_rule` (`all` or `any`, default `all`). Migration: `checks.vantage_server` (default 1),
  `checks.vantage_rule` (default `all`), table `check_vantages` (check, host; removing either removes
  the row), `agents.can_probe` and `agents.probe_policy`. Every existing check is the server alone.
- **FR-011** Saving refuses (`vantage_agent_unknown`, `vantage_agent_too_old`, `vantage_agent_off`,
  `vantage_kind_not_allowed`, `vantage_secret_not_allowed`, `vantage_request_not_allowed`,
  `vantage_content_not_allowed`, `vantage_required`, `vantage_speed`): an agent vantage on a host
  without an agent, an agent that never announced `probe`, one whose last policy is off, one whose
  policy does not allow the check's kind, secret, request or expectation; no vantage at all; a speed
  or local check with an agent vantage. A target outside an agent's scope is **not** refused (names
  resolve on the agent): the check view carries `vantage_warnings`.
- **FR-012** The scheduler runs a check that includes an agent in **rounds**: at each due time it
  runs the server's vantage (when chosen) and sends one job to each chosen agent at the same time,
  waits at most the check's timeout plus 5 s, and judges the round. A vantage whose agent is not
  connected, did not announce `probe`, refused, or did not answer in time is **unknown** for that
  round. A check with the server alone runs exactly as before.
- **FR-013** The check's state is the rule over the vantages that know: `all` fails when every one
  fails, `any` when one does. With none that knows, the check is unknown: nothing is reported to the
  engine and no availability is counted for the round.
- **FR-014** The combined result is reported under the check's own key, so **one incident** opens
  on the check; its reason is `@vantages_down|<failing vantages>|<failing>|<known>`, the server
  written as `Epiak`. Confirmation, recovery hold, flapping, micro-outages, reminders, maintenance
  and the availability series (`epiak_check_up`, `epiak_check_latency_seconds`,
  `epiak_check_seconds`) are the combined state's (decided: see *Decisions*). A check that includes
  the server keeps waiting for `vantage_hosts` (spec 019); one run only from agents does not.
- **FR-015** Each vantage's run is written as `epiak_check_vantage_up` and
  `epiak_check_vantage_latency_seconds` with the label `vantage` (`server` or the agent's host), and
  kept in memory as the vantage's status for the API.
- **FR-016** A retry after a failing round, inside the confirmation time, is a new round, as a
  server check retries today.
- **FR-017** The agent's results are taken only from the agent the job was sent to, for a job the
  server is waiting for; anything else is dropped. A host's agent reports its policy; the server
  stores it as it came (bounded: 64 targets, 64 ports) and never edits it.
- **FR-018** Configuration files (`checks:` in `configio`) round-trip `vantages` and
  `vantage_rule`; an absent key is the server alone.
- **FR-019** Texts: reason codes `vantages_down`, `probe_*` and the new error codes in `locales/`
  (en, pt-BR) and in the UI's catalogs.

### Part 3: the screens and the guides

- **FR-030** The check editor has **Run from**: *Epiak server* and each agent, as checkboxes. An
  agent that allows it shows one line of what it allows (kinds, targets, ports); one that does not
  is shown disabled with why (no file, file ignored and why, agent too old, agent never connected).
  With two or more vantages, **Down when**: *all fail* (default) or *any fails*, with one sentence
  each. A chosen agent whose scope does not cover the target shows a warning.
- **FR-031** The check's page shows, when it has more than the server, a row per vantage: name,
  state word, last time, latency, the reason, and its own heartbeat strip from
  `epiak_check_vantage_up`.
- **FR-032** The agent's section of the host page shows what the agent allows, read-only, with the
  file's path and "edit the file on the host to change it".
- **FR-033** Guides: `docs/guide/checks.md`, `docs/guide/agent.md` and their pt-BR twins: the file,
  each key, a minimal example, what it does not allow and why, the rule.
- **FR-034** Everything in en and pt-BR; works at 390 px; DESIGN.md (colour only on what fails).

## Decisions taken while writing (for the maintainer to confirm)

- **Rounds, not a stream of independent results.** The server drives every run, so a check's
  vantages are judged on the same moment, the retry and confirmation logic stays the server's, and
  the agent keeps no schedule and no secret between runs. The cost is a round trip per run.
- **Flapping and recovery on the combined state.** The incident is the check's; flapping counts its
  openings and closings, and recovery holds the check's return. Per-vantage flapping would need a
  per-vantage incident, which ADR-0021 rejected (one incident on the check). A vantage that blinks
  under rule `all` does not move the check at all, which is the point of the rule.
- **Unknown rounds count nothing**: not in availability, not in the strip. An SLA over a period when
  no vantage knew is computed over the rest, as for a check that did not run.
- **Vantage state lives with the scheduler, not as engine objects.** An engine object opens
  incidents; a vantage must not. Its "depends on its agent" is the agent's connection, read when
  the round starts and when its answer is due.
- **A refused run is unknown, not down**, including a redirect outside the scope: the agent cannot
  judge what it was not allowed to reach.
- **Default rule `all`**: the rule that tells a path from a service.

## Integration with specs 080, 082, 083 and 088 (2026-11-29)

This spec was written beside the JSON expectation (spec 080), the secrets rules (spec 082), the
heartbeat strip (spec 083) and the editor's Test action (spec 088), and merged after them. What the
merge decided:

- **FR-035 Test runs from the server only (decided).** `POST /checks/test` runs the draft from the
  Epiak server, as before, whatever its vantages. Sending an unsaved draft to agents would be safe
  (each agent applies its host's file) but not cheap: a test would wait on rounds, on agents that
  may be away, and would need its own limits on the agents' budget. So the editor says what is
  tested: with agents and the server, "Test runs from the Epiak server only; the agents run the
  check once it is saved"; with agents only, that the server may not reach what the agents reach.
  The note is computed in `check-test.ts` (`testScope`) and tested.
- **FR-036 The JSON expectation runs on agents.** `ProbeParams` carries `json_path`, `json_op` and
  `json_value`. A JSON expectation reads the answer, so it is a content expectation: the agent
  refuses it (`probe_content_not_allowed`) and the server refuses to save it
  (`vantage_content_not_allowed`) unless the host's file allows `content`. The agent sends back
  `http_json_invalid`, `http_json_missing|<path>` (the check's own path) and, for a value that does
  not match, `probe_json_mismatch|<path>`: the value found is the target's words and never leaves
  the host (FR-005). A test fails when a parameter of the check is missing from the wire
  (`TestWireCarriesEveryProbeParameter`).
- **FR-037 One redirect policy.** An agent's runs follow the server's redirect rule of spec 088
  (`secrets.SameEndpoint`: the secret's `Authorization` is dropped on a hop to another scheme, host
  or port) and the guard's cap of 3 redirects; the server's own checks keep Go's limit. Tested in
  `internal/probe/guard_test.go`.
- **FR-038 The strip is the heartbeat strip.** A vantage's row draws `components/Heartbeat` (spec
  083) from its stretches of `epiak_check_vantage_up`, with each stretch's mean
  `epiak_check_vantage_latency_seconds`, so a slow stretch is shorter like any check's; the strip
  of this branch was removed.
- Spec 082: a check's header values, body and query string stay hidden from those who cannot edit
  checks, in the check view and in a vantage's row. The job sent to an agent carries them, since
  the agent needs them to run the check, and the agent refuses a job its host's file does not allow;
  the agent service holds the secret back unless the host's last policy allows secrets.

## Success criteria

- **SC-001** `go list -deps ./cmd/epiak-agent | grep -c modernc` is 0, and the agent's binary grows
  by less than 300 KiB on amd64 (measured on the lab, reported in the PR).
- **SC-002** A check with the server alone writes the same series and opens the same incidents as
  before this spec (the existing tests pass unchanged).
- **SC-003** With a fake network, every refusal of FR-004 is made without a connection.
- **SC-004** On a real host, a check from the agent of a host with the file reaches a target in its
  scope and is refused for `127.0.0.1` and `169.254.169.254`.

## Tasks

### Part 1: probe decoupling, the agent's runner, the wire

- [x] T001 `internal/checkparams` (Params, kinds, speed default); `inventory` aliases them; `probe`
  takes kind and parameters and no longer imports `inventory`; `tools/checkdeps` lists
  `internal/inventory` as server-only.
- [x] T002 `probe.Guard` (resolve-and-dial, ping address, no proxy, redirect cap); server path
  unchanged; tests.
- [x] T003 `agentproto`: `FeatureProbe`, `TypeProbe`, `ProbeJob`, `ProbeResult`, `ProbePolicy`,
  `Results.Probes`, `Results.ProbePolicy`, limits; tests both ways (old reader, old writer).
- [x] T004 `internal/probepolicy`: the host file's parser (strict; permissions as `actions.d`) and
  the scope matching shared by agent and server; table tests.
- [x] T005 `internal/agent/probes`: the runner (limits, guard, sanitised results, logging); tests
  with a fake resolver and dialer and a fake clock, `-race`.
- [x] T006 Agent wiring: the feature, the request, the policy report on connect and change.

### Part 2: the server

- [x] T010 Migration; `inventory`: vantages and rule on checks, validation, store, aliases.
- [x] T011 `agentsrv`: `can_probe`, policy storage, `Probe(ctx, host, job)`, results routed to the
  waiting job; tests.
- [x] T012 `checks`: rounds, unknown, the rule, the reason, per-vantage status and series; tests.
- [x] T013 Engine node: `Probe` only when the server is a vantage (inventory test). The engine itself
  is unchanged: the combined result is reported under the check's key, so the existing engine tests
  cover the one incident; the round tests check the combined report and its reason.
- [x] T014 API: check input and view (`vantages`, `vantage_rule`, `vantage_warnings`,
  `vantage_status`), `GET /agents/vantages`, error codes; `configio`; texts.

Known limits of part 2: a configuration file that names an agent vantage imports only where that
agent is enrolled and allows it (as spec 070's `scan_from_agent`); a vantage whose agent later allows
less is kept on edits and shows the agent's refusal on its row.

### Part 3: screens and guides

- [x] T020 Check editor: Run from, Down when, warnings; `checkVantagesModel.ts` and vitest. The section is one
  quiet line for a check that runs from the server alone; the warnings of a draft are computed in the
  model (IPv4 ranges and exact names; IPv6 and the host's own address are left to `vantage_warnings`).
- [x] T021 Check page: a row per vantage with its strip.
- [x] T022 Host page: what the agent allows.
- [x] T023 Guides en and pt-BR; Playwright `e2e/vantages.spec.ts`.

### Before release (needs a real machine)

- [ ] T040 SC-004 on a real host, and the agent's size and memory with checks running.
  Run by hand on a disposable VM against a test server of this branch (2026-11-29): a check from the
  server and the agent with rule `all` stayed up while only the server's run failed and opened one
  incident, "down from Epiak, vmtest (2 of 2)", when both failed; a target outside the scope, `127.0.0.1`
  (until `allow: loopback`) and `169.254.169.254` were refused by the agent, their rows unknown and no
  incident; a file writable by others was ignored and the server refused to save an agent vantage on
  it. Left open: the agent's size and memory with checks running, and a run under the installed
  systemd unit.

### Review round

An independent review of the vantage code led to these changes. A refusal by the agent's guard with
any of its codes, including an unreadable port, now comes back as refused and the server records it as
unknown; a timeout too large to convert is clamped first. On an agent run a redirect to another
endpoint drops Authorization, Proxy-Authorization and Cookie whether they came from the secret or from
the check's headers; the server's own runs are unchanged. The server drops an answer whose check
differs from the run it waits for, run numbers start from the clock so they do not repeat after a
restart, and an answer that arrives together with the disconnect is kept. A round that writes nothing,
or whose commit fails, rolls its appender back; a vantage that becomes unknown keeps when it last
answered and how fast; an agent's duration is bounded by the run's timeout and a certificate end that
is before 2000 or more than twenty years away is ignored. The metadata blocklist adds 169.254.170.2,
fd00:ec2::23 and 192.0.0.192. A host named `server` is refused as a vantage (`vantage_reserved_name`),
a save fails when a chosen host has gone, and the method is compared in upper case at save, as the
agent does.
