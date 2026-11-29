# What makes Epiak different

Ideas that set Epiak apart, collected as they are decided. The README summarises the main ones;
this page keeps the longer description and the status of each.

Rule for this list: describe what each idea does and why it matters, and never claim it is the
first. Most good ideas have relatives elsewhere; what counts is how Epiak puts them together.

| Idea | What it gives you | Status | Source |
|---|---|---|---|
| **Stepped downsampling** | Detail fades in small steps as data ages, instead of falling off a cliff. You set two numbers (days of raw data, total retention) and Epiak derives the rest. Five years of history cost little more than one. | built | [ADR-0003](decisions/0003-collection-and-retention-model.md) |
| **Peaks survive** | Every summary keeps the minimum and maximum, not just the average, so "was there a spike?" still has an answer years later. | built | [ADR-0003](decisions/0003-collection-and-retention-model.md) |
| **Exact SLA at any age** | Availability is stored as counts of results, so a report on data five years old is as exact as one on yesterday. | built | [ADR-0003](decisions/0003-collection-and-retention-model.md) |
| **Checks and collection are separate** | "Is it up?" and "how is it doing?" are two first-class concepts with their own defaults (30 s and 60 s), so outage detection stays fast without paying for fine-grained metrics nobody reads. | built | [ADR-0003](decisions/0003-collection-and-retention-model.md) |
| **Monitoring packages** | Instead of starting from a blank page or from everything an exporter exposes, you pick a package per kind of machine (Linux host, Proxmox node, Windows host, Coolify, UniFi) and a depth: Availability (no exporter needed), Essential (the default) or Detailed, with per-module overrides for disk, network, services and so on. "Everything" stays available as an advanced option. Before applying, Epiak shows the series per host and the estimated disk it will cost. Measured on a real environment, the default exporter output is about 15 times what an essential set needs. | built | spec 005 |
| **One outage, one message** | Guests depend on their Proxmox node and services on their host, derived automatically and following migrations. A node outage is one incident listing everything it took down. | built | [ADR-0005](decisions/0005-alerting-and-notification-model.md) |
| **Noise control you can switch off** | Flapping becomes one "unstable" incident, open incidents remind until someone says "I'm on it", and each of these behaviors has a per-check off switch for those who want the raw stream. | built | [ADR-0005](decisions/0005-alerting-and-notification-model.md) |
| **Knowledge that writes its own first draft** | When an incident resolves, Epiak drafts what happened; a person adds the cause and the fix in one screen, and the next failure of that object shows "last time, this fixed it" on its page and in the Telegram message. Entries hang from the dependency graph Epiak already has, so a runbook for every `role=db` host or a note about a switch reaches the right incidents, each with the reason it was chosen. No AI needed. | built | [ADR-0015](decisions/0015-keep-a-knowledge-base-tied-to-monitored-objects.md), spec 009 |
| **One document for any AI** | Everything Epiak knows about an incident or object (dependencies, timeline, past incidents and how they were fixed, the knowledge that applies) in one versioned document, never with a secret in it. Copy it into any chat; every AI feature and the MCP server read the same one. Models can write drafts, never confirmed knowledge. | built | [ADR-0015](decisions/0015-keep-a-knowledge-base-tied-to-monitored-objects.md), spec 009 |
| **Predictive alerts, only when imminent** | "Disk full in ~6 days", computed by Epiak instead of a hand-written rule, and shown only when the problem is truly close, in the panel, never as a page. | built | spec 056 (ADR-0005) |

Status values: `idea` (discussed, not decided), `proposed` (in an ADR or spec under review),
`decided` (an ADR or spec is accepted), `built` (merged and released).
