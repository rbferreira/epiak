# Spec 098: four interface details after v0.1.0

Four small interface defects left after Epiak v0.1.0 (issue #316). The incident timeline
(`web/app/src/routes/Incidents.tsx`, `IncidentTimeline.module.css`) is explicitly out of scope.

## User stories

### US1: Coolify containers show a recognisable name

An operator viewing containers on the Containers screen, on a host's Containers section, or on a
container's page sees the linked Coolify application or service name (plus its component when one
Coolify resource runs several containers on the host) instead of Coolify's uuid-like container name.
The raw container name remains visible as secondary text and matched by search; stored identities,
URLs, and metric labels do not change.

### US2: Incident detail link uses the interface font

An operator reading an incident detail page sees the "Open <host>/<check> →" link set in the
interface sans font (`var(--font)`) like other links and object names (`DESIGN.md` §3, §7), not in
monospace.

### US3: Network map has no stray square and no HUD overlap

An operator viewing the network map sees no stray decorative square on leaf-grid blocks (and no
oversized viewport frame spilling into the minimap margins at Fit), and the minimap and map controls
never overlap at 1440 px or 390 px width.

### US4: Settings › Server has one Save action

An administrator editing Settings › Server sees a single sticky `SaveBar` (one primary "Save"
button and one "Cancel" button) covering both general server settings and the two-factor sign-in
policy, consistent with other Settings screens (`DESIGN.md` §4). Every field continues to save to
its existing API endpoint.

## Requirements

- **FR-001** A container linked to a Coolify resource (`coolify` populated from the Coolify host link
  in `internal/containers`) MUST display the Coolify resource name as its primary title on the
  Containers screen, the host page's Containers section, and the container detail page. When a
  Coolify resource has more than one container on the same host, the display title MUST append the
  component (`compose_service`, falling back to the raw container name when non-empty).
- **FR-002** When a container's display title differs from its raw container name and the raw name is
  non-empty, the raw container name MUST remain visible as secondary monospaced text. Stored
  identities, routes, and Prometheus metric labels MUST remain unchanged.
- **FR-003** Both client-side filtering (`containersModel.ts`) and server-side container search
  (`internal/containers/containers.go`) MUST match the Coolify resource name, Compose service name,
  and raw container name (case-insensitively). Lists MUST order rows by display title within each
  attention/state group.
- **FR-004** The incident detail page's "Open <object> →" link (`Incident.module.css` `.objectLink`)
  MUST use the interface font (`var(--font)`), matching other links and object names (`DESIGN.md`
  §3, §7). `Incidents.tsx` and `IncidentTimeline.module.css` MUST NOT be modified.
- **FR-005** The network map (`NetworkMap.tsx`, `NetworkMap.module.css`) MUST remove the stray port
  square (`blockPort`) drawn on leaf-grid blocks, and clamp the minimap viewport rectangle to the
  drawing bounds (omitting it when the whole map fits in view).
- **FR-006** The network map's bottom controls (zoom bar and pan hint) and minimap MUST sit in a
  shared layout container so they never overlap at 1440 px, intermediate widths, or 390 px (where the
  hint and minimap stay hidden and the zoom controls sit cleanly at bottom-left).
- **FR-007** Settings › Server (`Server.tsx`, `TwoFactorPolicy.tsx`) MUST present a single
  `SaveBar` with one primary "Save" button and one "Cancel" button covering both `PATCH /settings`
  and `PUT /settings/two-factor`. Unsaved changes to either MUST trigger the unsaved-changes guard
  and revert on Cancel; when both change, `PUT /settings/two-factor` saves first so an aborted
  re-authentication or missing administrator two-factor never half-saves settings or triggers
  retention loss.

## Success criteria

- **SC-001** Vitest table tests in `containersModel.test.ts` cover `labelOf` / `labelsOf` (Coolify
  application, multi-component service, plain Docker container, matching raw name, cross-host same
  Coolify name, empty name), search matching, and display-title sorting.
- **SC-002** Go table tests in `internal/containers/containers_test.go` cover searching by Coolify
  resource name, Compose service, raw name, and multi-word queries.
- **SC-003** `NetworkMap.test.tsx` verifies no stray `blockPort` square is rendered and minimap and
  zoom controls sit inside the shared HUD bar; visual inspection of 1440 px and 390 px screenshots
  confirms zero overlap and no stray square.
- **SC-004** Vitest tests verify Settings › Server renders a single "Save" button and saves general
  settings (`PATCH /settings`) and two-factor policy (`PUT /settings/two-factor`) cleanly.
- **SC-005** All lab checks pass (`npm run lint`, `vitest`, `npm run build`, `npm run check`,
  `gofmt -l`, `go vet`, `golangci-lint run`, `go test -count=1`), and Playwright e2e specs whose
  visible text or structure changed are updated.

## Tasks

- [x] T001 FR-001, FR-002, FR-003: Coolify display names and search in `internal/containers/containers.go`, `containersModel.ts`, `ContainerRow.tsx`, `Containers.tsx`, `HostContainers.tsx`, `Container.tsx`, `Containers.module.css`, tests, and `e2e/containers.spec.ts`
- [x] T002 FR-004: interface font for `.objectLink` in `Incident.module.css` (restoring plain `incident.go_object` in `Incident.tsx` and locales)
- [x] T003 FR-005, FR-006: remove `blockPort`, clamp minimap viewport, and lay out `.hud` in `NetworkMap.tsx`, `NetworkMap.module.css`, and `NetworkMap.test.tsx`
- [x] T004 FR-007: unify Settings › Server and Two-factor policy under one `SaveBar` in `Server.tsx`, `TwoFactorPolicy.tsx`, and tests
- [x] T005 SC-005: lab verification (Go and UI checks) and screenshots at 1440 px and 390 px (light and dark)

## Review round

An independent review tightened six details on top of the initial implementation:

1. `internal/containers` now computes `coolify_component` over the whole host per `(host_id, coolify_kind, coolify_uuid)` resource identity (and documents it in `specs/081-docker-containers/contracts/rest-api.yaml`), so display names no longer vary with filtered views, unloaded sibling lists, or same-named resources, and the UI derives labels directly from the payload in O(1) without `labelsOf`.
2. When scaled replicas share a Compose service inside the same Coolify resource, `coolify_component` appends the raw container name (`<service> (<name>)`) so replicas stay distinguishable, and the destructive "Forget" confirmation always includes the raw container name in both English and Portuguese (`containers.forget_title_named`).
3. `TwoFactorPolicy.tsx` writes the saved policy into the `["two-factor-policy"]` query cache before clearing its local draft so the radio never flickers back to the old policy while the background refetch runs.
4. `Server.tsx` wraps the form sections and two-factor policy in `<fieldset disabled={saving}>` so edits cannot be typed while `PUT /settings/two-factor` (including the re-authentication prompt) or `PATCH /settings` is in flight, and `Server.test.tsx` covers `PUT`-before-`PATCH` ordering, field locking, `PATCH` failure retry without repeating `PUT`, and the unsaved-changes guard on a policy-only change.
5. `NetworkMap.test.tsx` asserts that the leaf-grid `.block` rectangle is actually rendered before checking that no `5×5` port square exists, and the minimap viewport clamp is extracted to the pure `minimapViewport` helper in `network-map.ts` with unit tests in `network-map.test.ts`.
6. The colour `Segmented` control in `NetworkMap.tsx` is wrapped in a self-scrolling `.segScroll` container so labels like "Alerts only" never clip or overlap adjacent options at 390 px while keeping zero horizontal page scroll.
