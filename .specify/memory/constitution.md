# Epiak Constitution

Epiak (Old Tupi *epîak*, "to see, to look") is open-source monitoring that walks the middle way:
the robustness of the big systems (Zabbix, Prometheus, Checkmk) with the lightness and simplicity
of the small ones (Beszel, Uptime Kuma).

## Core Principles

### I. The Middle Way

Epiak MUST cover the scenarios that matter to a homelab or a mid-size infrastructure: is it up,
how is the host doing, what does the hypervisor say, who needs to know, and what happened over
time. It MUST NOT chase the long tail. A feature that only serves rare, enterprise-scale cases is
rejected unless an ADR shows it fits Principles II and V. The lists in *Scope and Constraints* are
binding: anything marked out of scope needs a constitution amendment to come back.

*Rationale:* the big systems are complete and heavy, the small ones are light and partial. The
value of Epiak is the deliberate gap between them.

### II. Lightweight, Measured

- Epiak MUST ship as a single binary per role and MUST run with no mandatory external service
  (no external database, broker, or cache required to start and operate).
- Lightness is a number, not an opinion. A resource budget (memory and CPU of the central process
  at the target scale) MUST be defined in an ADR from measurements, and an automated benchmark MUST
  enforce it. A change that breaks the budget fails the build until the budget is amended by ADR.
- The budget is defined at the target scale of 500 monitored hosts; 100 hosts is the floor the
  design MUST never fall below.

### III. API-First, Everything in the UI

- Every configuration and operation MUST be available through a public, versioned API.
- The web UI MUST consume that same public API; there are no UI-only endpoints.
- Every configuration that exists MUST be editable in the UI. Files are for import and export
  (backup, version control, provisioning) and MUST NOT be the only way to change anything.

### IV. Compatible, Not Reinvented

- Epiak MUST speak open formats where they exist (Prometheus exposition / OpenMetrics for metrics)
  and MUST be able to collect from existing exporters, so users keep what they already run.
- The basics MUST work without an Epiak agent: network checks plus existing exporters. An Epiak
  agent MAY exist as an optional extension for what exporters cannot do (executing remediation
  actions, local checks, hosts the server cannot reach). Installing it adds capabilities; not
  installing it MUST NOT break anything.
- Where another tool already does a job well (log storage, dashboards), Epiak integrates and links
  to it instead of rebuilding it.
- A custom protocol or format needs an ADR explaining why no open one fits.

### V. Simple Outside, Deep Inside

- A user MUST be able to explain, in one sentence, how their environment is monitored by Epiak.
- The basics MUST work with defaults and without reading documentation; advanced capabilities are
  allowed and encouraged but MUST be revealed progressively, never in the way of the basics.
- Documentation ships with the feature, in the same change.
- Simplicity is a quality criterion, not a veto: depth is welcome when it stays out of the way.

### VI. Secure by Default

- Authentication MUST be required from the first start. A default administrator password MAY
  exist, but it MUST be changed at the first login before anything else is allowed (UI and API
  alike); a default credential never stays usable.
- Unattended installation MUST be possible: the administrator password can be set by parameter at
  install or first start, in which case no forced change applies.
- Secrets (tokens, passwords, keys) MUST be encrypted at rest and MUST NOT appear in logs, API
  responses, or exports. The one exception: a secret Epiak generates MAY be shown once, at
  creation, to the person who created it (an API token's value, a generated backup password);
  after that it can never be read back.
- Any action that changes a monitored system (for example auto-remediation) MUST be explicitly
  enabled per target, restricted to an allow-list, and recorded in an audit log.

### VII. One Problem, One Notification

- Alerts MUST respect dependencies between monitored objects: when a parent fails, its dependents
  are suppressed and reported as impacted, not alerted separately.
- Alerts MUST be grouped and deduplicated; a single incident produces a single notification thread
  (open, updates, resolved).
- Aspiration: the notification names the probable root cause and lists the impacted hosts and
  services.

### VIII. Written Before Coded (golden rule)

- No feature is implemented without a specification. No structural decision is made without an
  ADR. Code is the result of what was written, and MUST be traceable to a spec and task.
- When implementation reveals the spec is wrong, the spec is updated first, then the code.

### IX. Global From Day One

- Epiak MUST ship internationalized, with English and Brazilian Portuguese from the first release.
- User-facing strings MUST NOT be hard-coded; translations live in simple per-language files, and
  adding a language MUST NOT require code changes.
- English is the language of the repository: code, comments, docs, ADRs, specs, and commits.

## Scope and Constraints

**Target.** Homelabs to mid-size infrastructures: 500 monitored hosts as the target, 100 as the
floor (Principle II).

**Platforms.** Linux hosts in v1. Windows hosts are on the roadmap.

**In scope for v1.**
- Availability: ICMP, TCP, DNS, HTTP(S) checks with curl-like parameters (method, headers, body,
  expected status and content), and TLS certificate expiry.
- Host metrics, collected from Prometheus-format exporters (Principle IV).
- Hypervisor awareness (Proxmox VE first): nodes, guests, storage, backups.
- Alerting with dependencies, grouping and notification channels (Principle VII).
- Auto-remediation under the guards of Principle VI.
- Availability (SLA) reports.

**Bounded.** Metric retention: one year is acceptable, five years is optimal, and retention beyond
five years is out of scope. Exact defaults come from the storage ADR.

**Maybe later (roadmap, needs a spec and ADR when picked up).**
- Log integration: query and link to an existing log system; Epiak never stores logs.
- SNMP for arbitrary vendors (custom MIBs, traps).
- Remote collectors for distant sites.
- Anomaly detection.
- Windows hosts.

**Out of scope (needs a constitution amendment).**
- Distributed tracing / APM.
- Container-scale, high-cardinality metrics (Kubernetes pod churn).
- Browser-driven synthetic journeys (HTTP checks with parameters cover the need).
- Network flow analysis (NetFlow, sFlow).
- Multi-tenancy.

## Development Workflow

1. **Constitution** governs everything below it.
2. **ADRs** live in `docs/decisions/`, written with the `adr-skill` workflow (intent interview,
   draft, agent-readiness review). Plans reference ADRs instead of restating decisions.
3. **Spec → clarify → plan → tasks** with the Spec Kit skills, under `specs/`. Every plan passes a
   Constitution Check; any violation is recorded with its justification in the plan's complexity
   tracking, or the plan changes.
4. **Implementation** happens per task. Implementation and translation MAY be delegated to another
   model; review, tests and merge stay with the reviewing agent and the maintainer.
   Translation is delegated in small blocks, at most two concurrent requests.
5. **Behavior** follows the Karpathy guidelines: surgical changes, no speculative complexity, a
   verifiable success criterion before writing code.
6. **Knowledge graph** (graphify) is kept current as the project grows.
7. **Visibility.** The repository stays private until v0.1. The license is chosen by ADR before it
   goes public. Nothing private (hostnames, IPs, credentials of the maintainer's environment) may
   enter the repository. The maintainer's environment is the reference test bed, but examples,
   fixtures and docs use reserved documentation values only: RFC 5737 / RFC 3849 addresses and
   RFC 2606 names (`example.com`, `.test`).

## Governance

- This constitution supersedes every other practice in the project.
- Amendments are made by pull request that states the change and its rationale, and bumps the
  version: MAJOR for removing or redefining a principle, MINOR for adding a principle or materially
  expanding guidance, PATCH for clarifications.
- Every spec, plan and review checks compliance; complexity that a principle would forbid MUST be
  justified in writing or removed.
- Runtime guidance for agents lives in `CLAUDE.md`.

**Version**: 1.0.1 | **Ratified**: 2026-10-13 | **Last Amended**: 2026-10-14
