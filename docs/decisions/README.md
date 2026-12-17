# Architecture Decision Records

Structural decisions of Epiak, one file each. The why behind them is in
[ADR-0001](0001-adopt-architecture-decision-records.md).

## Conventions

- File name: `NNNN-verb-phrase.md`, numbered in order.
- Status: `proposed`, `accepted`, `rejected`, `deprecated`, `superseded`.
- Accepted ADRs are not rewritten; a changed decision gets a new ADR that supersedes the old one.

## Index

| ADR | Title | Status | Date |
|-----|-------|--------|------|
| [0001](0001-adopt-architecture-decision-records.md) | Adopt architecture decision records | accepted | 2026-10-13 |
| [0002](0002-use-go-for-server-and-agent.md) | Use Go for the server and the agent | accepted | 2026-10-13 |
| [0003](0003-collection-and-retention-model.md) | Adopt stepped downsampling and separate check and collection intervals | accepted | 2026-10-13 |
| [0004](0004-embed-prometheus-tsdb-for-storage.md) | Embed the Prometheus TSDB library for time-series storage | accepted | 2026-10-13 |
| [0005](0005-alerting-and-notification-model.md) | Adopt a dependency-aware incident model with Telegram and webhook notifications | accepted | 2026-10-13 |
| [0006](0006-license-under-apache-2.md) | License Epiak under the Apache License 2.0 | accepted, amended by 0012 | 2026-10-13 |
| [0007](0007-store-configuration-in-embedded-sqlite.md) | Store configuration and history in embedded SQLite, with built-in backup | accepted | 2026-10-13 |
| [0008](0008-ship-an-outbound-only-agent.md) | Ship an outbound-only Linux agent with embedded collectors and host-defined actions | accepted | 2026-10-13 |
| [0009](0009-build-the-ui-with-react-and-uplot.md) | Build the UI as a React and TypeScript single-page app, with uPlot for charts | accepted | 2026-10-13 |
| [0010](0010-expose-a-prometheus-compatible-query-api.md) | Expose a Prometheus-compatible query API | accepted | 2026-10-14 |
| [0011](0011-set-the-resource-budget.md) | Set the resource budget with two reference profiles | accepted, amended by 0013 | 2026-10-14 |
| [0012](0012-accept-mpl-2-for-unmodified-dependencies.md) | Accept MPL-2.0 for dependencies used unmodified | accepted | 2026-10-15 |
| [0013](0013-measure-cpu-on-the-whole-machine.md) | Measure the server's CPU against the whole machine, and lower the standard memory limit | accepted | 2026-10-15 |
| [0014](0014-adopt-the-epiak-visual-language.md) | Adopt the Epiak visual language, with bundled fonts under the SIL Open Font License | accepted | 2026-10-17 |
| [0015](0015-keep-a-knowledge-base-tied-to-monitored-objects.md) | Keep a knowledge base of typed entries tied to monitored objects, read by AI through one context bundle | accepted | 2026-10-24 |
| [0016](0016-connect-ai-through-one-provider-chosen-by-the-administrator.md) | Connect AI through one provider chosen by the administrator, opt-in per feature, sending only the context bundle | accepted | 2026-10-25 |
| [0017](0017-run-discovery-plugins-as-sandboxed-webassembly.md) | Run discovery plugins as sandboxed WebAssembly modules on wazero, with Epiak's own interface and Go kit | accepted, amended by 0019 | 2026-11-15 |
| [0018](0018-discover-devices-by-unprivileged-scans-of-registered-ranges.md) | Discover devices by unprivileged scans of registered ranges, listed for review before they become hosts | accepted | 2026-11-15 |
| [0019](0019-collect-docker-containers-through-the-agent-as-sub-objects-of-their-host.md) | Collect Docker containers through the agent, as sub-objects of their host | accepted | 2026-11-29 |
| [0020](0020-require-a-second-factor-with-totp-and-re-authentication.md) | Sign in with TOTP as the second factor, and re-authenticate before the actions that take over an account or the installation | accepted | 2026-11-29 |
| [0021](0021-run-checks-from-agents-that-allow-it-on-the-host.md) | Run network checks from agents that allow it on the host, and combine the vantages with a rule | accepted | 2026-11-29 |
| [0022](0022-give-an-agent-plugin-the-thinking-and-keep-the-acting-in-epiak.md) | Give an agent plugin the thinking, and keep the acting in Epiak | accepted, amended by 0023 | 2026-12-03 |
| [0023](0023-let-the-agent-do-what-the-person-can-do-approved-by-risk.md) | Let the agent do what the person can do in Epiak, approved by risk and in one card a request | accepted | 2026-12-16 |
| [0024](0024-let-the-agent-study-at-night-into-a-notebook-of-its-own.md) | Let the agent study the installation at night into a notebook of its own, and only propose changes to the team's knowledge | accepted | 2026-12-16 |
