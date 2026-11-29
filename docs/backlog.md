# Backlog

Ideas deliberately left out of v1 live in GitHub issues with the
[`backlog` label](https://github.com/rbferreira/epiak/issues?q=label%3Abacklog). Each issue
says where its idea came from (the *Source* line in its body) and links the ADRs and specs it
touches. New ideas are opened as issues the same way. Each one is still decided by an ADR or a
spec before it is built.

Labels: `v2` (planned for v2 or after v1), `needs-adr` (needs an ADR or a structural decision
first), `security` and `follow-up` (left by code reviews), and
`ui`, `agent`, `ai` for the area.

This file keeps two things: the items already done, as history, and the index from each open
item to its issue.

## Done

| Item | Done by | Date |
|---|---|---|
| PromQL written from a plain-language question, reviewed before it is sent, checked and run once, rated in Insights (issue #66, AIOps item 4) | spec 072 | 2026-11-16 |
| Scanning from the agent: a range can be scanned by an agent on its segment instead of the server, queued per agent, skipped when the agent is offline (#126) | spec 070 | 2026-11-16 |
| Faster screens on small machines: knowledge search ranks over the index and counts to "1,000+", host page reads less (#91) | spec 073 | 2026-11-16 |
| Network map: hosts and found devices by subnet, shape by type, tree and radial views (#130) | spec 068 | 2026-11-16 |
| Discovery of devices, part 2: vendor from the IEEE registry, names from mDNS and NetBIOS, type and system hints, edits, rules, passive discovery, IPv6 neighbors (#124, #128) | spec 066 | 2026-11-16 |
| New device on the overview timeline and highlighted in the Found list (#125) | spec 066 | 2026-11-16 |
| Proxmox VE and Coolify as plugins, written with the kit and proven equal to the built-in readers through the plugin host against `bench/pvesim` and the Coolify simulator (#135, #136; the switch-over, which needs the project signing key, is the open item below) | spec 071 | 2026-11-16 |
| One object from several sources: identifiers from agents and plugins, suggestions, link by itself on equal name and address, confirm, dismiss and split (#115) | spec 069 | 2026-11-16 |
| Plugin host and Go plugin kit: sandboxed WebAssembly plugins on wazero, Settings › Plugins, the kit, harness and guide (#133, #134; the Proxmox VE and Coolify plugins, the #115 matching, the update check and signing in the release pipeline are later parts) | spec 067 | 2026-11-16 |
| Discovery of devices, part 1: ranges, scans, the Found list (#122) | spec 065 | 2026-11-15 |
| Suggested checks and package, shown and made with the host (#123) | spec 065 | 2026-11-15 |
| Threshold backtest: the form estimates the incidents its values would have opened in 30 days (#114) | spec 053 | 2026-11-15 |
| Remote-write ingestion from Prometheus (opt-in, per-source series cap) | spec 058 | 2026-11-15 |
| Link Telegram accounts to Epiak users (issue #73; the limit to linked users is a setting, off by default) | spec 061 | 2026-11-15 |
| Dependencies suggested from the traffic an agent sees (host to host; accept or dismiss on the host page) | spec 064 | 2026-11-15 |
| Predictive alerts, only when imminent: filesystems that reach their threshold within 7 days, shown in the panel only | spec 056 | 2026-11-15 |
| Dependencies between any objects (hosts and checks list any host, check or target; targets cannot yet list their own) | spec 051 | 2026-11-15 |
| Uninstall the agent from the UI (issue #82) | spec 059 | 2026-11-15 |
| Escalation: severity rising with repeats (the unacknowledged form is not built) | spec 042 | 2026-11-15 |
| YAML editor of the whole configuration | spec 050 | 2026-11-15 |
| Saved views of the object list and Insights | spec 047 | 2026-11-15 |
| Dependency tree view of the overview (List / Tree on the object list) | spec 052 | 2026-11-15 |
| Alert rules written in PromQL (issue #90) | spec 062 | 2026-11-15 |
| Notification routing rules and on-call schedules | spec 060 | 2026-11-15 |
| AIOps item 3: tuning suggestions from incident history (rules only, no AI) | spec 057 | 2026-11-15 |
| Labels that are easy to add, see, colour and sort by | spec 021 | 2026-11-13 |
| Native MCP server (fifteen tools; twenty since spec 016) | spec 010 | 2026-10-29 |
| AIOps, items 1 and 5: probable cause and incident summary | spec 010 | 2026-10-29 |
| Incident summary | spec 010 | 2026-10-29 |
| Rated probable cause | spec 010 | 2026-10-29 |
| AI provider in the UI (ADR-0016) | spec 010 | 2026-10-29 |
| AI spending cap | spec 015 | 2026-11-13 |
| MCP analytics tools | spec 016 | 2026-11-13 |
| Knowledge base (ADR-0015) | spec 009 | earlier |
| "Last time, this fixed it" | spec 009 | earlier |
| Links and runbooks on incidents | spec 009 | earlier |
| Context bundle (served as `get_incident_context`) | specs 009 and 010 | earlier |
| Insights screen | spec 008 | earlier |
| Noise avoided | spec 008 | earlier |
| A designed PDF of the availability report (issue #86) | spec 054 | 2026-11-15 |
| Recovery confirmation | spec 014 | 2026-11-13 |
| Epiak from the inside | spec 018 | 2026-11-13 |
| Agent address apart from the public URL | spec 011 | 2026-11-03 |
| Notification storm when Epiak's own network blips (issue #37, closed) | spec 019 | 2026-11-13 |
| Disable and remove many at once | spec 017 | 2026-11-13 |
| Disable a host; machines that start on demand | spec 020 | 2026-11-13 |
| Update failure reasons translated | no spec (review follow-up, PR #42) | 2026-11-13 |
| Health report on a schedule | spec 044 | 2026-11-15 |
| Weekly check-up | spec 044 | 2026-11-15 |
| Collected metrics shown: charts for what the packages keep, sections, and an "All metrics" view per host (issue #182) | spec 031 | 2026-11-14 |
| Refused enrolments audited without a limit (issue #95) | spec 033 | 2026-11-14 |
| SSE connections per principal (issue #97) | spec 033 | 2026-11-14 |
| Default limit on the Prometheus series and label queries (issue #98) | spec 033 | 2026-11-14 |
| Host-sourced text fenced as data for models and MCP clients (issue #93); agent history pruned and removed with its host (issue #96); credentials already stored in webhook and cluster URLs flagged and warned about (issue #99) | spec 034 | 2026-11-14 |
| Bulk and single removal of a Proxmox host agree (issue #101) | spec 035 | 2026-11-14 |
| Touch targets on charts and the times footer (issue #103) | spec 035 | 2026-11-14 |
| Installable mobile app (issue #88): web app manifest, icons, service worker for the app shell only | spec 039 | 2026-11-14 |
| Epiak's profile: a setting for the profile its own use is compared against (#100) | spec 038 | 2026-11-14 |
| Availability without a first 400: the overview says which hosts have a host check (#102) | spec 038 | 2026-11-14 |
| Readers inside the path: a Proxmox or Coolify reader's failure is held under the path's incident (#106) | spec 038 | 2026-11-14 |
| Off-site backup targets (issue #75): S3-compatible storage and SFTP | spec 040 | 2026-11-14 |
| Channels beyond Telegram and webhook (issue #71): email, ntfy, Discord, Slack | spec 037 | 2026-11-14 |
| Demo mode with generated history (issue #111): `epiak demo` | spec 041 | 2026-11-14 |
| Public status page (issue #85): chosen objects under display names, secret link, optional open page, 90-day strip, rate limited | spec 055 | 2026-11-15 |
| Presence history and latency on the host page: seven-day online and gone strip with returns, round-trip time and jitter of the ping checks, no TTL (issue #129) | spec 048 | 2026-11-15 |
| Events on charts (issue #112): incidents, maintenance, actions, agent updates and changes drawn on a host's and a check's charts. The public endpoint for CI deploys and the link to the probable cause are not done | spec 043 | 2026-11-15 |
| Baseline band on charts (issue #113): the usual range per hour of the week behind a line. Thresholds against it are not done | spec 043 | 2026-11-15 |
| External heartbeat ("dead man's switch", issue #69): an opt-in ping to an address the administrator chooses, while the engine runs | spec 046 | 2026-11-15 |
| Verify after an action (issue #117): the host's failing checks run again at once and the timeline says whether they pass | spec 045 | 2026-11-15 |
| Diagnose button (issue #118): four read-only diagnostics shipped in the agent, run from the incident page, output on the timeline and in the context bundle | spec 045 | 2026-11-15 |

## Open items

Partly done items are listed with what is already done. Their issue covers the rest.

| Item | Issue |
|---|---|
| Predictive alerts (the imminent-only form is done, spec 056; the rest stays open) | #68 |
| Notification routing rules and on-call schedules (done, spec 060; the issue covers the rest) | #70 |
| External heartbeat ("dead man's switch"; the opt-in ping is done, spec 046) | #69 (`v2`) |
| Dependencies between any objects (done, spec 051; targets cannot yet list their own) | #72 |
| PostgreSQL as an alternative database | #74 |
| High availability of the server | #76 |
| Native agent for Windows and macOS (partly done: the Windows package for `windows_exporter`, spec 022) | #77 (`needs-adr`) |
| Unprivileged agent with a minimal root helper | #78 |
| Arguments for agent actions | #79 |
| Automatic remediation | #80 |
| Dashboard editor | #83 |
| Dependency tree view of the overview (done, spec 052; the issue covers the rest) | #87 (`v2`) |
| Query result cache | #92 |

### Follow-ups of 2026-11-13

Left by the code reviews and the specs of that day: worth doing, not done.

| Item | Issue |
|---|---|
| Coolify against more instances | #104 |
| Network storm without a path named | #105 |

### Advanced mode: insights, knowledge and AI

These keep Epiak light and easy from homelab to mid-size companies: each item has to be useful on
its own and stay out of the way of the basics (Principle V of the constitution). Each one still needs
its spec. The rules for AI items (opt-in, the AI proposes and people confirm, measured) are in each AI
issue.

#### Knowledge base

| Item | Issue |
|---|---|
| Expiring drafts (parked: set aside in favour of filtering and grouping, ADR-0015) | #107 |
| AI provider fallback | #108 (`ai`) |

#### Insights

| Item | Issue |
|---|---|
| Health report on a schedule (done, spec 044) | #109 (`ai`) |
| Saved views (done, spec 047) | #110 |

#### Charts, thresholds and dependencies

| Item | Issue |
|---|---|
| Threshold backtest (done, spec 053) | #114 |
| Events on charts (done in part, spec 043: the public endpoint for CI deploys is open) | #112 |
| Baseline band (done, spec 043: thresholds against it are open) | #113 |

#### Actions and remediation

| Item | Issue |
|---|---|
| Logs on demand | #119 |
| Remediation approved in Telegram | #120 |

#### AIOps

The AIOps idea is split by item. Items 1, 3, 4 and 5 are done (see the Done table).

| Item | Issue |
|---|---|
| AIOps item 2: anomaly detection against a weekly baseline | #64 (`ai`) |

## Network discovery

Finding what is on the network, instead of only monitoring what someone registered. Placed
after v1. The rules for the section are in each issue.

| Item | Issue |
|---|---|
| Discovery through controllers and SNMP (also listed as *Network controllers* under Discovery plugins) | #127 (`v2`) |
| Network security findings | #131 (`v2`, `needs-adr`) |
| Screenshots of web services | #132 (`v2`) |

## Discovery plugins

Each source of objects as a plugin: an administrator switches on the ones that fit the network,
and anyone can write a new one. The mechanism is decided in
[ADR-0017](decisions/0017-run-discovery-plugins-as-sandboxed-webassembly.md).

| Item | Issue |
|---|---|
| 1. Switch the built-in Proxmox VE and Coolify readers over to their plugins (written and proven in spec 071; needs the signing key, a "has run" memory for plugin objects, series from `metrics` and the migration of connected clusters and instances: see spec 071, *Later part*) | #135, #136 |
| Docker and Podman | #137 (`v2`) |
| Kubernetes | #138 |
| XenServer and XCP-ng | #139 |
| Network controllers | #127 (same item as *Discovery through controllers and SNMP*) |
