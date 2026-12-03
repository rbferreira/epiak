# Plan: Things in the Place People Look for Them

No API change. Everything is in `web/app` and `docs/guide`.

## Redirects (FR-001)

`routes/moved.ts` holds two pure functions that map an old address to the new one and keep every
parameter: `/containers?view=V&q=Q` becomes `/hosts?view=containers&show=V&q=Q`;
`/settings/status-pages?...` becomes `/charts/status-pages?...`. `routes/Moved.tsx` is the route
element that reads the location and navigates with `replace`. Unit tests cover both functions and the
element.

## Status pages beside charts and panels (US1)

- `routes/settings/StatusPages.tsx` and its stylesheet move to `routes/`; the frame is the one
  Panels uses (title, line, the Charts tabs, the primary button), not `SettingsFrame`.
- `Charts.tsx` gets a third tab, `status`, for an administrator; `App.tsx` adds
  `/charts/status-pages` under `RequireAdmin` and redirects the old address.
- `sections.ts` drops the section; the go-to field lists "Status pages" as a screen of Charts
  (`goto-data.ts` gets the list of screens that live inside a place, tested).
- `api/screens.json` points at the new file.

## Containers inside Hosts (US2)

- `Containers.tsx` becomes `ContainersView({ switcher })`: the counters, search and list it has
  today, without its own page frame; its view lives in `?show=` (the host views keep `?view=`),
  its search in `?q=`. `useView` takes the parameter's name.
- `Hosts.tsx` extracts the List / Tree / Containers / Map switch as `HostShape`; with
  `?view=containers` it renders `ContainersView` in place of the host counters and list.
- `places.ts` loses Containers (side bar, bottom bar, "G D"); the go-to field lists
  "Containers" as a view of Hosts.
- The container's page goes back to the containers view (`BackLink` learns a remembered key).

## Plugins (US3)

- `sections.ts` gets the group `plugins`, holding the Plugins card; the index shows it before
  System.
- `Plugins.tsx` lists every plugin as a row of the house list (name, mark for the state, facts line:
  version, maker, objects, last read); the row action is Turn on (when it is ready) or Open, behind
  the toggle Turn off and Remove. A new `pluginsModel.ts` (tested) decides the state, the action and
  the facts. Turn off is `PATCH active=false`; Remove asks first and lists what goes with it.

## Document and guides (US4, FR-004)

`settings-inventory.md`; the guides `status-pages`, `plugins`, `docker`, `ui` in `docs/guide` and
`docs/guide/pt-BR` say the new places.

## Tests (SC-001..003)

vitest: `moved.test.ts`, `Moved.test.tsx`, `goto-data.test.ts`, `places.test.ts`,
`sections.test.ts`, `pluginsModel.test.ts`, `containersModel` (show parameter). Playwright: a new
`places.spec.ts` (old addresses, containers inside Hosts, a plugin turned off and removed from its
row); `containers.spec.ts` and `screens.spec.ts` updated.
