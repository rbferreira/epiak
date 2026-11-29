---
status: accepted
date: 2026-10-13
decision-makers: maintainer
---

# Adopt architecture decision records

## Context and Problem Statement

Epiak is built spec-first (Constitution, Principle VIII): no structural decision is made without a
written record. Much of the implementation will be done by coding agents, which have no memory of
past conversations. A decision that lives only in a chat transcript is lost to them, and a plan that
restates a decision drifts from it. Decisions need one durable, reviewable home in the repository.

## Decision

- Every structural decision (language, storage, protocols, data model, security model, packaging,
  licensing) is recorded as an ADR in `docs/decisions/`, numbered `NNNN-verb-phrase.md`.
- Each ADR is written to be implementable by an agent from the ADR alone: explicit, measurable
  constraints; a specific decision; stated non-goals; consequences that map to follow-up work.
- Before drafting, the decision is explored with the maintainer one question at a time (intent
  interview). After drafting, it is reviewed for agent-readiness before it is accepted.
- Lifecycle: `proposed` → `accepted` | `rejected`; later `deprecated` or `superseded`. Accepted ADRs
  are not rewritten: later learnings are appended with a date, and a changed decision gets a new ADR
  that supersedes the old one, linked both ways.
- Specs and plans under `specs/` reference ADRs by number instead of restating them.
- The index in `docs/decisions/README.md` is updated in the same change as the ADR.

Non-goals: ADRs do not record feature behavior (that is the job of specs) nor trivial choices such
as naming and formatting.

## Consequences

* Good, because agents and new contributors can learn why the system is shaped as it is without
  asking.
* Good, because plans stay short: they point to decisions instead of re-arguing them.
* Bad, because every structural change costs a written document before code, which slows the first
  iterations. This cost is accepted on purpose.

## Alternatives Considered

* Decisions only in specs/plans: rejected because cross-cutting decisions would be repeated in many
  plans and drift between them.
* A single design document: rejected because it hides the history of a decision and invites silent
  rewrites.
