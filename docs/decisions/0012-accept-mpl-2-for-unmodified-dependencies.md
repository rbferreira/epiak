---
status: accepted
date: 2026-10-15
decision-makers: maintainer
---

# Accept MPL-2.0 for dependencies used unmodified

## Context and Problem Statement

ADR-0006 licenses Epiak under Apache-2.0 and allows dependencies under Apache-2.0, MIT, BSD and ISC.
ADR-0008 embeds node_exporter's collectors in the agent, so that metric names and labels match the
stock exporter.

node_exporter's collectors are one Go package, linked whole. Two of its dependencies are under the
Mozilla Public License 2.0:

| Library | Version | Pulled in by |
|---|---|---|
| `github.com/hashicorp/go-envparse` | v0.1.0 | the os-release collector |
| `github.com/cyphar/filepath-securejoin` (its `pathrs-lite` package) | v0.6.1 | the SELinux collector, through `github.com/opencontainers/selinux` |

The license check of ADR-0006 fails on them, so spec 003 cannot pass CI as it stands.

MPL-2.0 is a weak copyleft license, applied file by file:

- changes to an MPL-2.0 file must be published under MPL-2.0;
- the rest of the program keeps its own license, Apache-2.0 here;
- whoever distributes a binary must tell its recipients where to get the source of the MPL-2.0
  files (section 3.2 of the license).

## Decision Drivers

* Keep the node_exporter metric names and labels (ADR-0008).
* No legal review for the people who install Epiak, the goal of ADR-0006.
* Low maintenance: no fork to keep in step with every node_exporter release.

## Considered Options

* Accept MPL-2.0 for dependencies used unmodified
* Fork the collector package without the two collectors
* Write Epiak's own collectors

## Decision Outcome

Chosen option: **accept MPL-2.0 for dependencies used unmodified**.

### Rules

- **MPL-2.0 joins the allow list** of ADR-0006, for libraries Epiak uses as published.
- **Never modified in Epiak's tree.** If an MPL-2.0 file needs a change, the change goes upstream,
  or into a public fork under MPL-2.0.
- **`NOTICE` lists every MPL-2.0 library** linked into a binary, with where its source is. This is
  how recipients of a binary learn where to get that source.
- **Other weak copyleft licenses stay out.** LGPL, EPL and the like each need their own ADR. The
  ban on strong copyleft (GPL, AGPL) of ADR-0006 is unchanged.
- Epiak's own code stays under Apache-2.0.

### Consequences

* Good, because the agent keeps the stock collectors whole, with no fork to maintain.
* Good, because MPL-2.0 binds only its own files: using a library unmodified asks nothing of Epiak's
  code or of the people who run it.
* Bad, because a company with an allow list that lacks MPL-2.0 may need one review before using
  Epiak.
* Bad, because every release has to keep the `NOTICE` list right. A check does it.

### Confirmation

- `make licenses` (CI) fails on a library whose license is not on the allow list.
- `make licenses` also fails when an MPL-2.0 library linked into a binary is missing from `NOTICE`.

## Pros and Cons of the Options

### Accept MPL-2.0 for dependencies used unmodified

* Good, because it costs one line in the allow list and a list in `NOTICE`.
* Bad, because it widens the allow list, so a later MPL-2.0 dependency comes in without a new ADR.
  The `NOTICE` check makes each one visible in review.

### Fork the collector package without the two collectors

* Good, because the allow list stays as it is.
* Bad, because every node_exporter release would need the fork brought up to date.
* Bad, because the agent would lose the os-release and SELinux metrics.

### Write Epiak's own collectors

* Good, because Epiak would control the collectors' code and dependencies.
* Bad, because it is a large piece of work, and keeping the metric names identical to
  node_exporter's would be a constant effort.

## More Information

- Decided by the maintainer on 2026-10-15, after the license check failed on spec 003.
- Amends ADR-0006 (allowed licenses). Related: ADR-0008 (embedded collectors).
- License text: `https://mozilla.org/MPL/2.0/`.
