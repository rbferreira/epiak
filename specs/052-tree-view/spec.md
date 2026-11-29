# Feature Specification: Dependency Tree View of the Overview

**Feature Branch**: `tree-view`

**Created**: 2026-11-15

**Status**: Draft

**Input**: Issue #87 (maintainer, 2026-10-16, listed for v2): each user chooses between the
overview's list and a tree of nodes and their dependents, with the same search and label filter.
It shares its layout work with the Network map item.

**Decisions this spec builds on**: spec 004 (the web UI and the overview), spec 021 (labels and
"runs on"), spec 019/020 (dependencies between hosts and checks). No new ADR: nothing here changes
a decision. No new API: the Hosts screen already reads `GET /hosts` (`depends_on`, `runs_on`) and
`GET /checks` (`host`, `depends_on`).

## User Scenarios & Testing

### US1 - See what depends on what (P1)

On the object list, a toggle between **List** (the default, today's table) and **Tree**. In the
tree, each object is a node and its dependents are nested below it: a guest under its Proxmox
node, a check under its host, a host under the host it depends on. A node with several parents
appears under each of them. Nodes with children can be collapsed and expanded.

**Acceptance**:
1. Given a Proxmox node `pve1` running guest `vm1`, when the user chooses Tree, then `vm1` is
   nested under `pve1`.
2. Given a host `web1` with the check `site`, then `site` is nested under `web1`.
3. Given a host `app1` that depends on `db1` and `cache1`, then `app1` appears under both.
4. Given a node with children, when the user collapses it, its children are hidden; expanding it
   shows them again. Collapsing one occurrence does not collapse the same object elsewhere.

### US2 - Same filters in both views (P1)

The search and the label filter act on the tree as on the list. A match keeps its ancestors
visible, so the user sees where it sits.

**Acceptance**:
1. Given search `vm1`, then the tree shows `vm1` under `pve1`, and `pve1` (its ancestor), and
   nothing else.
2. Given a label filter, the same rule applies.
3. Given no match, the tree shows the same "nothing matches" message as the list.

### US3 - The choice is remembered on this browser (P2)

The chosen view is kept in the browser (`localStorage`, key `epiak.objects.view`), so the next
visit opens the same view. It is a per-browser convenience: if the browser refuses storage, the
view still works and falls back to List.

## Requirements

- **FR-001** The object list has a List / Tree toggle; List is the default and renders exactly as
  today.
- **FR-002** A host's parents are its `runs_on` host (when known) and each host in its
  `depends_on`. A check's parents are its host and each host in its `depends_on`. A parent that is
  not in the list is ignored, and an object is never its own parent.
- **FR-003** Objects with no parent are roots. Each object is listed once per parent; a cycle in
  the data never loops the screen.
- **FR-004** Each node shows its state with the same badge as the list, its name (a link to its
  screen, as in the list), its kind and its labels.
- **FR-005** Sibling order is the list's default order: problems first, then by name.
- **FR-006** Search, label filter and the problems-only toggle apply to the tree as to the list;
  matches and their ancestors are shown, nothing else.
- **FR-007** Collapse state is kept on the screen only (not stored).
- **FR-008** Every visible text is in `en` and `pt-BR`.

## Assumptions

- **A1 Tree parents include `runs_on`.** The issue speaks of "dependents", but a guest under its
  Proxmox node is the example the maintainer gave, and `runs_on` is the dependency the list
  already shows as "on". A host with both `runs_on` and `depends_on` appears under each.
- **A2 Ancestors only, not descendants, of a match.** Following "a match keeps its ancestors
  visible", a match's own dependents are hidden unless they match too. The user clears the search
  to see the whole tree.
- **A3 Column sort and the bulk selection are list-only.** The tree uses the default order and is
  read-only; the sort controls in the bar keep acting on the list. The bulk selection checkboxes
  do not appear in the tree.
- **A4 No paging in the tree.** The list's "show more" (200 rows) does not apply; a homelab
  holds hundreds of objects, so the tree renders them all.
- **A5 The view is a browser choice, not a server preference.** There is no per-user store on the
  server to reuse, and the issue asks for a choice, not a shared setting.
- **A6 Targets (kind `target`) are roots**: they have no parent in the data.

- **A7 Hosted checks are read from `GET /checks`.** The overview lists only standalone checks and
  counts a host's checks in the host; the tree needs each hosted check as a node. Its state is the
  check's own (up, down, unknown, or maintenance and disabled as the Checks screen shows it), not the
  engine's "impacted", which the overview does not give per check.
- **A8 The host check is not a node.** It is the host itself (as in the overview).
