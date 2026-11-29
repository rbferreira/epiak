# Implementation Plan: Dependencies Between Any Objects

**Branch**: `deps-any` | **Date**: 2026-11-15 | **Spec**: [spec.md](spec.md)

## Summary

`depends_on` stays a JSON list of strings in `hosts` and `checks`; an entry may now be
`check:<id>` or `target:<name>` as well as a host name, so no migration and every stored value
stays valid. `inventory.Nodes` turns references into node keys (`host:x`, `check:N`,
`target:t`); the engine, cause and knowledge packages already follow `Parents` by key.
`hostDeps` returns one graph over all three kinds (hosts keyed by bare name as before, `check:N`,
`target:t`), so the existing `checkGraph`/`findCycle` and the readers' cycle checks cover the new
kinds with no change of shape.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | `depends_on` of the existing routes accepts references; one read route for candidates |
| VI. Everything editable in the UI | Host form and check form use one `DependsPicker` |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Texts in English and Brazilian Portuguese; guide in both |

## Decisions

- **Id for checks in storage**, name form only in files (as windows do): a rename must not break
  a dependency, an import must not depend on ids.
- **Normalise at write**: a reference to a host check becomes the host's name; duplicates drop;
  sorted, as today.
- **Cycle edges**: owner host of a check and host of a target are edges of the graph, so
  `host → its own check → host` is a cycle.
- **Cause tie-break**: a check with its own host and a dependency host at the same distance keeps
  its own host as "its host" (`hostOf`).
- **Candidates are searched on the server**: no list of every check shipped to the browser.

## Files

`internal/inventory/{inventory,checks,nodes,deps}.go`, `internal/cause/rules.go`,
`internal/api/{monitoring,deps}.go`, `internal/configio/monitoring.go`, `locales/*.json`,
`web/app/src/forms/DependsPicker.tsx`, `routes/{HostForm,CheckForm}.tsx`, UI catalogs, `docs/guide/`.
