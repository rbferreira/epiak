# Implementation Plan: Network Map

**Branch**: `network-map` | **Date**: 2026-11-16 | **Spec**: [spec.md](spec.md)

## Summary

A UI-only screen. Pure logic (subnet grouping, node merging, shapes, forest, layouts) is in
`network-map.ts` and `tree-layout.ts`, tested with vitest. One component draws SVG.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | No new route; existing reads only |
| VII. Calm interface | Neutral nodes; color only on an open incident; unmonitored devices are outlines |
| VIII. Written first | Spec, plan and tasks before the code |
| IX. Global | en and pt-BR |

## Decisions

- **Shared forest.** `buildTree` moves from `overview-tree.ts` to `tree-layout.ts` made generic
  (`TreeNode<R>`); `overview-tree.ts` re-exports it, so spec 052's code and tests do not change.
  `tree-layout.ts` also holds the two geometries (tidy tree with leaf grids, radial rings).
- **One tree per subnet**, root a synthetic subnet node; parents: `runs_on` host in the same subnet, else the gateway, else the root.
- **SVG in a scroll container**; zoom is the size of the SVG, so no pointer code.
- **View in `localStorage`** (`epiak.networkmap.view`) in try/catch.

## Files

- `web/app/src/routes/tree-layout.ts` (+ test): forest, tree and radial geometry.
- `web/app/src/routes/network-map.ts` (+ test): nodes, subnets, shapes, groups.
- `web/app/src/routes/NetworkMap.tsx` (+ css): the screen. `App.tsx`: the route.
- `Found.tsx` (button, `?q=`), `Hosts.tsx` (link), `discovery-data.ts` (`type?`), `overview-tree.ts`.
- Locales, guide pages (en, pt-BR), `docs/backlog.md`, one e2e test.
