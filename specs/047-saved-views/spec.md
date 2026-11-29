# Feature Specification: Saved views of the object list and Insights

**Feature Branch**: `saved-views`

**Created**: 2026-11-15

**Status**: Draft

**Input**: GitHub issue #110 (from OpsiMate, spec 008 clarification of 2026-10-24): "The overview's
search and label filter saved under a name, offered in a list by the overview and Insights. Spec 008
carries the filter in the screen's link instead. Build this only if people miss it."

**Decisions this spec builds on**: spec 004 (the object list with its search by name and filter by
label; the URL carries them; FR-009), spec 008 (Insights carries the same filter in its link; named
views were sent to the backlog there), spec 004's pinned charts (per-user data, own routes under
`/me/`), ADR-0014 and `docs/design/DESIGN.md` (the look). No new ADR: no structural decision changes.

## The problem

The search text and the label filter live in the link, so a filter that is used every day has to be
typed or chosen again each time, and it cannot be given a name ("the prod databases", "my team").
The maintainer's filters are per person: one team's view must not appear in another's list.

## Scope

A **view** is a name plus the two filters the two screens share: the search text and one label
(`key=value`). The period, the sort, the problems-only switch and the Insights tab are not part of a
view; they stay as they are in the link.

## User Scenarios & Testing

### User Story 1 - Save the filter under a name (Priority: P1)

Someone filters the object list or Insights by a search text, a label, or both. A "Views" menu offers
to save the filter under a name. The name is kept on the server for that user.

**Acceptance Scenarios**:

1. **Given** a search text or a label is set, **When** the person names it and saves, **Then** the view
   appears in the menu of their own list and of Insights, and nobody else sees it.
2. **Given** a name that is empty, longer than 60 characters, or already used by the same person,
   **When** saved, **Then** the form says why, and nothing is saved.
3. **Given** a read-only token, **When** it tries to save, **Then** the server refuses (403), and the
   menu offers no save.

### User Story 2 - Apply a view (Priority: P1)

Choosing a view in the menu sets the search text and the label on the current screen, through the
same URL the filter uses, so the result can be bookmarked or shared like any filter.

**Acceptance Scenarios**:

1. **Given** a saved view, **When** it is chosen on the object list, **Then** the search and the label
   are set and the list shows what they match; the period, the sort and the problems switch on Insights
   or the list are kept.
2. **Given** the same view, **When** chosen on Insights, **Then** every figure on the screen is for the
   filter of the view, as it is for the filter typed by hand.

### User Story 3 - Rename and delete (Priority: P2)

A view can be renamed or deleted from the menu. Renaming keeps the filter; deleting removes only the
view, never the objects or incidents it matched.

**Acceptance Scenarios**:

1. **Given** a view, **When** renamed to a name the person already uses, **Then** the server refuses
   with the name taken and the view keeps its old name.
2. **Given** a view changed meanwhile in another tab, **When** renamed or deleted from a stale page,
   **Then** the server refuses (412) and the page reloads the list.

### Edge Cases

- **No saved views and no filter**: the object list and Insights look exactly as before; the menu is
  not rendered at all. The menu appears once a filter is set (to save it) or a view exists.
- **Twenty views**: the limit. A twenty-first is refused with the limit in the message.
- **A label whose object is gone**: the view stays; it simply matches nothing until the label comes back.
- **A user deleted**: their views go with them (cascade).

## Requirements *(mandatory)*

- **FR-001**: A view holds a name (1 to 60 characters after trimming, unique per user), a search text
  (at most 200 characters), a label (empty, or `key=value` with a non-empty key, at most 200
  characters); at least one of the search text and the label is set.
- **FR-002**: Each user has at most 20 views. The routes are `GET`, `POST /me/views`,
  `PATCH` and `DELETE /me/views/{id}` (contracts/rest-api.yaml). A user sees and changes only their own;
  another user's view is not found (404).
- **FR-003**: `PATCH` changes the name only; `DELETE` removes the view. Both need `If-Match` with the
  view's version, as the pinned charts do (412 when it changed).
- **FR-004**: Viewers, operators and administrators may keep views, as they may pin charts. A
  read-only token may read them and may not change them (403).
- **FR-005**: The menu is one component shared by the object list (route `/hosts`, which holds the
  search and the label of spec 004) and Insights. It is rendered only when a filter is set or the
  person has a view.
- **FR-006**: Applying a view writes the search and the label into the URL of the current screen,
  replacing those two parameters and no others.
- **FR-007**: Every visible text is in `en` and `pt-BR`, in the UI catalog; server messages in
  `locales/`. The guide (en and pt-BR) explains the menu.
- **FR-008**: Views are not part of the configuration export. The export carries no user-scoped data
  (spec 006 and `internal/configio`: no users, no history); the pinned charts of spec 004 are not in it
  either, and views follow them. Backups copy the database as they always did.

## Success Criteria

- **SC-001**: With no views and no filter, the object list and Insights render with no extra element
  (checked by the UI test of the menu's condition and by the e2e test of the list, unchanged).
- **SC-002**: A view saved by one user is absent from every other user's list (API test).
- **SC-003**: Applying a view produces the same URL and the same figures as typing its filter by hand.

## Assumptions

- **"The overview" is the object list.** The search by name and the label filter of spec 004 are on
  the list of objects (`/hosts`, `routes/Hosts.tsx`); the first screen (`routes/Overview.tsx`) has
  neither. The menu goes on the list and on Insights, the two places that carry the filter.
- **Scope is search and label only.** The issue names "the search text and label filter"; the period,
  sort and problems switch are not saved, so a view means the same whatever period is open.
- **Names are unique per person, case-sensitively.** Two views with the same name would be a menu
  people cannot tell apart; the server refuses the second.
- **Limit 20 per user**, the order of the menu is alphabetical by name (the server keeps creation
  order; the UI sorts).
- **No export, no sharing.** A view is the person's own, like a pinned chart. Sharing a filter remains
  the link, as spec 008 says.
- **Migration 0023**, the next free number at merge (the loader requires numbers 1 to N with no
  gaps; see the plan).
