// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));

import NetworkMap from "./NetworkMap";

afterEach(() => {
  cleanup();
  localStorage.clear();
  vi.restoreAllMocks();
});

beforeEach(() => {
  getMock.mockReset();
  getMock.mockImplementation((path: string) => {
    if (path === "/me") return Promise.resolve({ username: "admin", role: "admin", kind: "user" });
    if (path === "/hosts") {
      return Promise.resolve([
        { name: "ucg", address: "192.0.2.1", plugin: { plugin: "unifi", id: "gateway/1" } },
        { name: "pve1", address: "192.0.2.10", proxmox: { id: "node/pve1" } },
        { name: "vm1", address: "192.0.2.11", proxmox: { id: "qemu/101" }, runs_on: "pve1" },
      ]);
    }
    if (path === "/overview") {
      return Promise.resolve({
        counts: {},
        objects: [
          { key: "host:ucg", name: "ucg", kind: "host", state: "up", problems: 0 },
          { key: "host:pve1", name: "pve1", kind: "host", state: "up", problems: 0 },
          { key: "host:vm1", name: "vm1", kind: "host", state: "down", problems: 1 },
        ],
        incidents: [
          {
            id: 42,
            root: "host:vm1",
            root_name: "vm1",
            severity: "critical",
            state: "open",
            reason: "ICMP timeout",
            maintenance: false,
            impacted_count: 0,
            acknowledged_by: null,
            opened_at: "2026-11-17T10:00:00Z",
          },
        ],
      });
    }
    if (path === "/discovery/devices") {
      return Promise.resolve({
        devices: [{ id: 9, address: "192.0.2.50", names: ["printer.test"], state: "new", type: "printer" }],
      });
    }
    if (path === "/discovery/ranges") return Promise.resolve({ ranges: [] });
    if (path === "/labels") return Promise.resolve({ labels: [] });
    return Promise.resolve({});
  });
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={["/network-map"]}>
        <NetworkMap />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("NetworkMap hybrid screen", () => {
  it("shows idle summary with open alerts & facets, inspects selected nodes with impact chain, collapses/focuses branches, and renders minimap", async () => {
    const user = userEvent.setup();
    const { container } = mount();

    await waitFor(() => expect(container.querySelector('a[href="/hosts/vm1"]')).not.toBeNull());
    await waitFor(() => expect(container.querySelector('a[href*="192.0.2.50"]')).not.toBeNull());

    // Idle side panel lists open alerts and facets, and minimap is rendered.
    const summarySide = screen.getByRole("complementary", { name: "netmap.side_summary" });
    expect(summarySide).toHaveTextContent("vm1");
    expect(screen.getByRole("button", { name: "netmap.minimap_hide" })).toBeInTheDocument();

    // Clicking vm1 in the idle alerts list selects it and switches side panel to Node details + impact chain.
    await user.click(summarySide.querySelector("button[data-alert='critical']") as HTMLElement);
    const details = screen.getByRole("complementary", { name: "netmap.details" });
    expect(details).toHaveTextContent("ICMP timeout");
    expect(details).toHaveTextContent("netmap.path_impact");
    expect(details.querySelector('a[href="/hosts/vm1"]')).not.toBeNull();
    expect(details.querySelector('a[href="/incidents/42"]')).not.toBeNull();

    // Clicking ancestor pve1 in the impact chain jumps selection to pve1.
    await user.click(screen.getByRole("button", { name: "pve1" }));
    expect(screen.getByRole("complementary", { name: "netmap.details" })).toHaveTextContent("pve1");

    // Focusing pve1's branch shows the focus breadcrumb trail, and exiting restores the whole map.
    await user.click(screen.getByRole("button", { name: "netmap.focus_branch" }));
    expect(screen.getByRole("navigation", { name: "netmap.focus_trail" })).toBeInTheDocument();
    await user.click(screen.getAllByRole("button", { name: /netmap\.exit_focus/ })[0] as HTMLElement);
    expect(screen.queryByRole("navigation", { name: "netmap.focus_trail" })).toBeNull();

    // Clearing selection returns the side panel to Summary and filters; hiding & reopening side panel works.
    await user.click(screen.getByRole("button", { name: /netmap\.clear_selection/ }));
    expect(screen.getByRole("complementary", { name: "netmap.side_summary" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "netmap.side_collapse" }));
    expect(screen.queryByRole("complementary", { name: "netmap.side_summary" })).toBeNull();
    await user.click(screen.getByRole("button", { name: /netmap\.side_expand/ }));
    expect(screen.getByRole("complementary", { name: "netmap.side_summary" })).toBeInTheDocument();

    // Monitored-only hides Found devices; Horizontal, Radial, and Alerts-only colour mode render cleanly.
    await user.click(screen.getByRole("button", { name: "netmap.filter_monitored" }));
    expect(container.querySelector('a[href*="192.0.2.50"]')).toBeNull();
    await user.click(screen.getByRole("radio", { name: "netmap.view_tree_down" }));
    expect(container.querySelector('a[href="/hosts/vm1"]')).not.toBeNull();
    await user.click(screen.getByRole("radio", { name: "netmap.view_radial" }));
    expect(container.querySelector('a[href="/hosts/vm1"]')).not.toBeNull();
    await user.click(screen.getByRole("radio", { name: "netmap.color_none" }));
    expect(screen.queryByRole("list", { name: "netmap.facets" })).toBeNull();
  });

  it("places zoom controls and minimap in one shared bottom bar and draws no stray port square on leaf-grid blocks", async () => {
    getMock.mockImplementation((path: string) => {
      if (path === "/me") return Promise.resolve({ username: "admin", role: "admin", kind: "user" });
      if (path === "/hosts") {
        return Promise.resolve(
          Array.from({ length: 10 }, (_, i) => ({ name: `h${i + 1}`, address: `192.0.2.${10 + i}` })),
        );
      }
      if (path === "/overview") {
        return Promise.resolve({
          counts: {},
          objects: Array.from({ length: 10 }, (_, i) => ({ key: `host:h${i + 1}`, name: `h${i + 1}`, kind: "host", state: "up", problems: 0 })),
          incidents: [],
        });
      }
      if (path === "/discovery/devices") return Promise.resolve({ devices: [] });
      if (path === "/discovery/ranges") return Promise.resolve({ ranges: [] });
      if (path === "/labels") return Promise.resolve({ labels: [] });
      return Promise.resolve({});
    });
    const { container } = mount();
    await waitFor(() => expect(container.querySelector('a[href="/hosts/h1"]')).not.toBeNull());
    // The 10 leaves sit inside a dashed leaf-grid block with no stray 5x5 port square.
    expect(container.querySelectorAll("svg rect[class*='block']")).toHaveLength(1);
    const rects = [...container.querySelectorAll("svg rect")];
    expect(rects.some((r) => r.getAttribute("width") === "5" && r.getAttribute("height") === "5")).toBe(false);
    // Zoom controls and minimap share the same HUD bar parent so they never overlap.
    const zoom = screen.getByRole("group", { name: "netmap.zoom" });
    const miniToggle = screen.getByRole("button", { name: "netmap.minimap_hide" });
    expect(zoom.parentElement?.parentElement).toBe(miniToggle.closest("[class*='minimap']")?.parentElement);
    // The colour segmented control sits inside its own scroll container so narrow viewports never clip labels.
    const colorGroup = screen.getByRole("radiogroup", { name: "netmap.color" });
    expect(colorGroup.parentElement?.className).toMatch(/segScroll/);
  });

  it("applies each center request once so zooming after panning does not jump back to the centered node", async () => {
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(800);
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(600);
    const user = userEvent.setup();
    const { container } = mount();

    await waitFor(() => expect(container.querySelector('a[href="/hosts/vm1"]')).not.toBeNull());

    const canvas = screen.getByRole("region", { name: "netmap.canvas" });
    const readTransform = () => {
      const g = canvas.querySelector("svg > g");
      const raw = g?.getAttribute("transform") ?? "";
      const m = /^translate\(([-\d.]+),([-\d.]+)\) scale\(([-\d.]+)\)$/.exec(raw);
      return m ? { x: Number(m[1]), y: Number(m[2]), scale: Number(m[3]) } : null;
    };

    // Center on vm1 from the alerts list.
    const summarySide = screen.getByRole("complementary", { name: "netmap.side_summary" });
    await user.click(summarySide.querySelector("button[data-alert='critical']") as HTMLElement);
    const centered = readTransform();
    expect(centered).not.toBeNull();

    // Pan away with the keyboard, then zoom in: the viewport must stay around the panned center.
    for (let i = 0; i < 5; i++) fireEvent.keyDown(canvas, { key: "ArrowRight" });
    const panned = readTransform();
    expect(panned?.x).toBeCloseTo((centered?.x ?? 0) - 240, 1);

    await user.click(screen.getByRole("button", { name: "netmap.zoom_in" }));
    const zoomed = readTransform();
    expect(zoomed).not.toBeNull();
    const s0 = panned?.scale ?? 1;
    const s1 = zoomed?.scale ?? 1;
    expect(s1).toBeGreaterThan(s0);
    const expectedX = 400 - ((400 - (panned?.x ?? 0)) / s0) * s1;
    expect(zoomed?.x).toBeCloseTo(expectedX, 1);
  });

  it("collapses a branch of the radial map from the keyboard, as the tree's button does", async () => {
    const user = userEvent.setup();
    const { container } = mount();
    await waitFor(() => expect(container.querySelector('a[href="/hosts/vm1"]')).not.toBeNull());
    await user.click(screen.getByRole("radio", { name: "netmap.view_radial" }));
    expect(container.querySelector('a[href="/hosts/vm1"]')).not.toBeNull();
    const button = container.querySelector('g[role="button"][aria-label="netmap.branch_collapse"]') as SVGGElement;
    expect(button).not.toBeNull();
    fireEvent.keyDown(button, { key: "Enter" });
    expect(container.querySelector('a[href="/hosts/vm1"]')).toBeNull();
  });

  it("keeps the way back: a collapsed branch of the radial map still has its pill to expand it", async () => {
    const user = userEvent.setup();
    const { container } = mount();
    await waitFor(() => expect(container.querySelector('a[href="/hosts/vm1"]')).not.toBeNull());
    await user.click(screen.getByRole("radio", { name: "netmap.view_radial" }));
    fireEvent.keyDown(container.querySelector('g[role="button"][aria-label="netmap.branch_collapse"]') as SVGGElement, { key: "Enter" });
    expect(container.querySelector('g[role="button"][aria-label="netmap.branch_expand"]')).not.toBeNull();
  });

  it("does not pan on a mere hover after a press was released outside the canvas", async () => {
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(800);
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(600);
    const { container } = mount();
    await waitFor(() => expect(container.querySelector('a[href="/hosts/vm1"]')).not.toBeNull());
    const canvas = screen.getByRole("region", { name: "netmap.canvas" });
    const before = canvas.querySelector("svg > g")?.getAttribute("transform");
    fireEvent.pointerDown(canvas, { pointerId: 1, button: 0, buttons: 1, clientX: 100, clientY: 100 });
    fireEvent.pointerMove(canvas, { pointerId: 1, buttons: 1, clientX: 103, clientY: 100 });
    // The button went up outside: no pointerup came. Hovering back must not drag the map.
    fireEvent.pointerMove(canvas, { pointerId: 1, buttons: 0, clientX: 300, clientY: 250 });
    expect(canvas.querySelector("svg > g")?.getAttribute("transform")).toBe(before);
  });

  it("keeps the selection when the minimap is clicked", async () => {
    const user = userEvent.setup();
    const { container } = mount();
    await waitFor(() => expect(container.querySelector('a[href="/hosts/vm1"]')).not.toBeNull());
    await user.click(screen.getByRole("complementary", { name: "netmap.side_summary" }).querySelector("button[data-alert='critical']") as HTMLElement);
    expect(screen.getByRole("complementary", { name: "netmap.details" })).toBeInTheDocument();
    const mini = container.querySelector("svg[class*='miniBody']") as SVGElement;
    expect(mini).not.toBeNull();
    fireEvent.click(mini);
    expect(screen.getByRole("complementary", { name: "netmap.details" })).toBeInTheDocument();
  });

  it("lists no alert the search hides, so a click on the list is never a dead button", async () => {
    const user = userEvent.setup();
    const { container } = mount();
    await waitFor(() => expect(container.querySelector('a[href="/hosts/vm1"]')).not.toBeNull());
    const alerts = () => screen.getByRole("complementary", { name: "netmap.side_summary" }).querySelector("button[data-alert='critical']");
    await user.type(screen.getByRole("searchbox"), "vm");
    expect(alerts()).not.toBeNull();
    await user.clear(screen.getByRole("searchbox"));
    await user.type(screen.getByRole("searchbox"), "ucg");
    expect(alerts()).toBeNull();
  });

  it("draws no branch pill while a search is on, since a filter shows every branch open", async () => {
    const user = userEvent.setup();
    const { container } = mount();
    await waitFor(() => expect(container.querySelector('a[href="/hosts/vm1"]')).not.toBeNull());
    expect(container.querySelector('g[role="button"][aria-label="netmap.branch_collapse"]')).not.toBeNull();
    await user.type(screen.getByRole("searchbox"), "vm");
    expect(container.querySelector('a[href="/hosts/vm1"]')).not.toBeNull();
    expect(container.querySelector('g[role="button"][aria-label="netmap.branch_collapse"]')).toBeNull();
  });
});
