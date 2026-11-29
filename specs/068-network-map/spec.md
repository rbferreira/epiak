# Feature Specification: Network Map

**Feature Branch**: `network-map`

**Created**: 2026-11-16

**Status**: Draft

**Input**: Issue #130: devices grouped by subnet, type shown by shape, state by color; tree and
radial views. It shares its layout work with the dependency tree of the overview (spec 052).

**Decisions this spec builds on**: ADR-0018 and spec 065 (the Found list and its API), spec 052
(the forest of a dependency tree), spec 021 ("runs on"), spec 005/012 (readers), ADR-0014 and
`docs/design/DESIGN.md` (tokens only, square corners, color only on what is open). No new ADR and
no new API: every read the screen needs exists (`GET /hosts`, `GET /overview`,
`GET /discovery/devices`, `GET /discovery/ranges`).

## User Scenarios & Testing

### US1 - See the network by subnet (P1)

The **Network map** screen (`/network-map`) draws one panel per IPv4 subnet. Its nodes are the
monitored hosts (by their address) and the Found devices that are not hosts yet. A host and a device
with the same address (or a device already made into that host) are one node.

**Acceptance**:
1. Given hosts `web1` (192.0.2.10) and `db1` (192.0.2.11) and a device 198.51.100.7, then there are
   two panels, `192.0.2.0/24` and `198.51.100.0/24`, with two nodes and one node.
2. Given a registered discovery range `192.0.2.0/25` named "Office" and a host at 192.0.2.10, then it
   is in the panel of that range ("Office"), not in a /24 panel.
3. Given a host and a device at 192.0.2.10, then the panel has one node.
4. Given a host whose address is a name or an IPv6 address, then it is in the panel "Other".

### US2 - Type by shape, state by color (P1)

**Acceptance**:
1. A router, switch or access point is a diamond; a machine (Proxmox node, Coolify server, server,
   NAS, workstation, or a host of unknown kind) is a square; a guest or application (VM, container,
   Coolify resource, a host that runs on another) is a circle; an end device (printer, camera,
   phone, TV, IoT) is a triangle; a device of unknown type is a hexagon.
2. Only a node with an open incident is colored (the incident's severity; impacted in medium). Up,
   maintenance, disabled and no-data nodes are neutral, and the state is also written under the name.
3. A Found device that is not a host is drawn as an outline with a dashed border, in the neutral
   color. It is not a problem.

### US3 - Vertical, horizontal and radial views; interactive navigation (P1)

Toggles choose **Topology** (the whole network under one root) or **Subnet** (one panel per subnet),
and **Vertical** (the default, left-to-right columns), **Horizontal** (top-to-bottom levels) or
**Radial** (radial dendrogram). Choices are kept on this browser.

**Acceptance**:
1. Given a Proxmox node `pve1` and guest `vm1`, `vm1` is below `pve1`; uplinks (`depends_on` to a
   host) hang switches and access points under their upstream device.
2. Given a router in the network or subnet, the other private nodes are behind it.
3. Given a parent with many leaf siblings, the vertical and horizontal trees keep them in a tidy
   grid centered on their parent with a trunk connection, and the radial view spaces every leaf on
   the outer ring and separates inner-node labels without overlap.
4. Dragging pans the canvas in 2D, `Ctrl`/pinch-wheel and zoom buttons (`−`, `Fit`, `+`) scale
   smoothly around the pointer or center, and `Fit` scales the drawing to the viewport.
5. Any branch with children can be collapsed or expanded in place (preserving an alert indicator if
   a hidden descendant has an open incident), or focused as the root of the map with a breadcrumb
   way back.

### US4 - Master-detail side panel, minimap, filter and navigate (P1)

A single-row toolbar above the workspace holds search, grouping (`Topology` | `Subnet`), view
(`Vertical` | `Horizontal` | `Radial`), colour (`Alerts only` | `Kind` | `<label>`) and quick scope
toggles (`Alerts`, `Monitored only`, `Collapse branches`). The workspace splits into the interactive
canvas on the left (with bottom-left `- Fit +` zoom controls and a bottom-right collapsible
**Minimap** showing the full layout, alert beacons and a clickable/draggable viewport frame) and a
collapsible **Side Panel** on the right that never covers map nodes:
- With no node selected, the side panel lists open alerts on the map (clicking centers and selects
  the node), clickable colour facets (`Show only`), and the shape legend.
- Clicking a node selects it, highlights its path to the root, and switches the side panel to the
  node's details: state, open incident reason, address/subnet, labels, direct actions (**Open host** /
  **View in Found**, **Open incident**, **Focus branch**, **Collapse/Expand**), and a clickable
  **Path and impact** chain (ancestors from the root down to impacted children). Double-clicking (or
  clicking an already-selected node) opens its target page directly. Card surfaces are never tinted
  (`DESIGN.md`).

### US5 - Reach it (P2)

Its own **Map** place on the side rail (#239), a **Network map** button on the Found screen, and a
**Map** choice next to List / Tree on the Hosts screen.

## Requirements

- **FR-001** `/network-map` reads existing endpoints only. A person who cannot read discovery (not
  an administrator) sees the hosts alone.
- **FR-002** A node's subnet is the most specific registered range that holds its address, else its
  /24. Only IPv4 is placed; anything else goes to "Other".
- **FR-003** A node shows its name, its address and, when it is not up or no data, its state word.
  Shape and color never carry meaning alone: every node has an accessible name with the type and state.
- **FR-004** The forest is `buildTree` of `tree-layout.ts`, shared with the overview's tree
  (spec 052), which now imports it from there.
- **FR-005** Readers' parent links (`runs_on`) are used inside a subnet; a parent in another subnet
  is ignored for placement and shown in the node's tooltip.
- **FR-006** Texts in `en` and `pt-BR`.

## Assumptions

- **A1 Device `type`.** Read from a field `type` of the device when present (`router`, `switch`,
  `access-point`, `printer`, `camera`, `nas`, `server`, `workstation`, `phone`, `tv`, `iot`,
  `unknown`); any other value or none is `unknown`. Works on today's API.
- **A2 Five shapes, not one icon per type.** DESIGN.md rejects an icon for every label. The type
  word is in the tooltip and the accessible name.
- **A3 Host type** comes from the reader's link (`proxmox.id` `node/…`, `coolify.id` `server/…` are
  machines; `qemu/`, `lxc/`, `application/`, `service/`, `database/` are guests), else a host with
  `runs_on` is a guest, else a machine. A host that is also a device keeps its own type, except a
  machine host takes a router/switch/access-point/endpoint type from its device.
- **A4 The gateway** is the router of the subnet with the lowest address (device type or a router
  host). A subnet with none has none.
- **A5 Only `runs_on` makes parent links**; `depends_on` is not topology and stays in the overview tree.
- **A6 Ignored devices are not drawn** (the Found list's default).
- **A7 No new side-rail entry**: the map is a view of hosts and of Found, reached from both.
- **A8 Zoom is a scale of the drawing** (buttons, 50% to 200%), not pointer panning; scrolling pans.
- **A9 Radial labels are radial text** so that 250 siblings on a ring do not overlap.
- **A10 A host with no IPv4 address** (a Coolify application, a service known by name) takes the
  subnet of the host it runs on, following `runs_on` upwards, and is drawn under it; only hosts whose
  chain reaches no address stay in *other*. Added after the first look at production (2026-11-16),
  where 38 of 66 hosts landed in *other*.
