# Implementation Plan: Dependency Tree View of the Overview

**Branch**: `tree-view` | **Date**: 2026-11-15 | **Spec**: [spec.md](spec.md)

## Summary

The object list gets a List / Tree toggle. The tree is built in the browser from data the Hosts
screen already has: the overview rows, `GET /hosts` (`depends_on`, `runs_on`) and `GET /checks`
(`host`, `depends_on`). The pure logic (parents, forest, pruning by the filter) lives in
`overview-tree.ts` and is tested; the rendering is one component. The list's code is untouched
except for the toggle and the branch that picks the view.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| III. API first | No new route; the two existing reads the screen already makes (`/checks` is read only when Tree is chosen) |
| VII. Calm interface | Same state badge as the list; collapsed by choice, expanded by default |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Texts in English and Brazilian Portuguese |

## Decisions

- **Tree built in the browser.** The server already sends every row and every dependency; a tree
  endpoint would duplicate them.
- **Pure function for the shape.** `buildTree(rows, parentsOf, keep)` returns the forest, with
  each occurrence's path as its id (for collapse state) and cycles cut on the path.
- **`/checks` fetched only in Tree.** Checks' host and dependencies are not in the overview rows;
  the List does not pay for the request.
- **localStorage for the choice** (`epiak.objects.view`), wrapped in try/catch, as the theme keys.

## Files

- `web/app/src/routes/overview-tree.ts` (+ `overview-tree.test.ts`): parents, forest, pruning.
- `web/app/src/routes/ObjectTree.tsx` (+ `ObjectTree.module.css`): the nested list.
- `web/app/src/routes/Hosts.tsx`: the toggle, the view choice, the `/checks` query, and the branch
  that renders the tree instead of the table. Kept small on purpose (another branch edits this file).
- `web/app/src/locales/en.json`, `pt-BR.json`: the new texts.
- `docs/guide/` and `docs/guide/pt-BR/`: how to use the view. `docs/backlog.md`: move #87 to Done.
