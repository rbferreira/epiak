---
status: accepted
date: 2026-10-13
decision-makers: maintainer
---

# License Epiak under the Apache License 2.0

## Context and Problem Statement

The constitution keeps the repository private until v0.1 and requires the license to be chosen by
ADR before it goes public. Epiak is meant to be used, deployed and extended by anyone, including
inside companies, without legal review getting in the way.

The license must also be compatible with what Epiak embeds. The main dependency, the Prometheus
TSDB library (ADR-0004), is Apache-2.0. The frontend libraries under consideration (React, uPlot)
are MIT.

## Decision Drivers

* Adoption: a license that companies already accept without review.
* Compatibility with the embedded dependencies, starting with the Prometheus TSDB library.
* An explicit patent grant from contributors.
* Low ceremony for contributors: no separate agreement to sign.

## Considered Options

* Apache License 2.0
* MIT License
* GNU AGPL 3.0

## Decision Outcome

Chosen option: **Apache License 2.0**.

### Rules

- **`LICENSE`** at the repository root holds the unmodified license text, as published by the
  Apache Software Foundation.
- **`NOTICE`** at the repository root names the project. When a release bundles a dependency that
  ships its own NOTICE file (the Prometheus TSDB library does), that file's content is carried into
  the release's NOTICE, as the license requires.
- **Source headers.** Every source file starts with a short header:

  ```
  // Copyright The Epiak Authors
  // SPDX-License-Identifier: Apache-2.0
  ```

  The comment syntax follows the file's language. "The Epiak Authors" means everyone who
  contributed; the git history is the record of who they are.
- **Contributions.** Contributions are accepted under the same license, as section 5 of the license
  already states. There is no contributor license agreement.
- **Dependencies.** A new dependency must have a license compatible with Apache-2.0. Strong copyleft
  licenses (GPL, AGPL) are not compatible for code linked into Epiak's binaries.

### Consequences

* Good, because Apache-2.0 is widely accepted by companies, and it is the license of Prometheus,
  Kubernetes and most of the tools Epiak sits next to.
* Good, because it includes an explicit patent grant, and it ends that grant for anyone who sues
  over patents in the work.
* Good, because the Prometheus TSDB library is under the same license, so embedding it needs only
  the attribution already planned in ADR-0004.
* Bad, because the NOTICE file and the attribution of bundled dependencies are a duty on every
  release. The release checklist covers it.
* Bad, because anyone may offer Epiak as a hosted service, or ship a closed fork, without giving
  changes back. This is accepted: adoption matters more than protection for this project.

### Confirmation

- `LICENSE` matches the text published at `https://www.apache.org/licenses/LICENSE-2.0.txt`.
- A CI check fails if a source file lacks the SPDX header.
- A CI check lists the licenses of all Go and frontend dependencies and fails on one that is not on
  an allow list of licenses compatible with Apache-2.0.
- The release artifact contains `LICENSE` and a `NOTICE` that includes the bundled dependencies'
  notices.

## Pros and Cons of the Options

### Apache License 2.0

* Good, because of the patent grant and the wide acceptance.
* Good, because it matches the main embedded dependency.
* Bad, because it is longer than MIT and adds the NOTICE duty.

### MIT License

* Good, because it is the shortest and simplest permissive license.
* Bad, because it has no explicit patent grant.
* Bad, because Epiak would still carry the Apache-2.0 NOTICE duty for the Prometheus library, so
  the simplicity gain is small.

### GNU AGPL 3.0

* Good, because it forces anyone offering a modified Epiak as a service to publish their changes.
* Bad, because many companies forbid AGPL software outright, which works against adoption.
* Bad, because it would make the contribution and dependency rules heavier for a project of this
  size.

## More Information

- Chosen by the maintainer on 2026-10-13.
- Related: ADR-0004 (Prometheus TSDB library, Apache-2.0).
- License text: `https://www.apache.org/licenses/LICENSE-2.0`.
