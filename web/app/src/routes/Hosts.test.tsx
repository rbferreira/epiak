// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../api/client";

const getMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));

import Hosts from "./Hosts";

const row = (name: string, state = "up", over: Record<string, unknown> = {}) => ({ key: "host:" + name, name, kind: "host", state, problems: 0, ...over });
let overview: { counts: Record<string, number>; incidents: unknown[]; objects: unknown[] };

// What the Prometheus API answers: web1 is at 98% of its CPU and memory, which is what the screen must
// not take for an alert.
const promBody = (url: string) => {
  const query = new URLSearchParams(url.split("?")[1] ?? "").get("query") ?? "";
  const busy = /clamp|MemAvailable|filesystem/.test(query) && !/epiak_check_up/.test(query);
  const result = busy ? [{ metric: { host: "web1", mountpoint: "/" }, value: [0, "98"] }] : [];
  return { status: "success", data: { result } };
};
const prom = (url: string) => Promise.resolve({ ok: true, json: () => Promise.resolve(promBody(url)) } as Response);

afterEach(() => {
  cleanup();
  localStorage.clear();
  vi.unstubAllGlobals();
});

beforeEach(() => {
  overview = { counts: {}, incidents: [], objects: [row("web1"), row("db1")] };
  getMock.mockReset();
  getMock.mockImplementation((path: string) => {
    if (path === "/me") return Promise.resolve({ username: "op", role: "operator", kind: "user" });
    if (path === "/overview") return Promise.resolve(overview);
    if (path === "/hosts") return Promise.resolve([]);
    if (path.startsWith("/query")) return Promise.resolve(promBody(path)); // the Prometheus API, through the client
    return Promise.resolve([]);
  });
  vi.stubGlobal("fetch", vi.fn((url: string) => prom(url)));
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={createMemoryRouter([{ path: "/hosts", element: <Hosts /> }], { initialEntries: ["/hosts"] })} />
    </QueryClientProvider>,
  );
  return qc;
}

describe("Hosts and a number past a limit", () => {
  it("draws no rule and no mark, and counts no attention, for a host at 98% with nothing open", async () => {
    mount();
    await screen.findAllByText("web1");
    await waitFor(() => expect(screen.getAllByText("98%").length).toBeGreaterThan(0));
    expect(document.querySelectorAll("tr[data-rule]")).toHaveLength(0);
    expect(document.querySelectorAll("[data-level]")).toHaveLength(0);
    const attention = screen.getByRole("button", { name: /hosts\.view_attention/ });
    expect(attention).toHaveAttribute("aria-pressed", "false"); // opened on All
    expect(attention).toHaveTextContent("0");
  });
});

describe("Hosts view and selection", () => {
  it("keeps the view it opened on when a host recovers", async () => {
    overview.objects = [row("web1", "down"), row("db1")];
    const qc = mount();
    const attention = await screen.findByRole("button", { name: /hosts\.view_attention/ });
    expect(attention).toHaveAttribute("aria-pressed", "true");
    overview = { ...overview, objects: [row("web1"), row("db1")] };
    await qc.invalidateQueries({ queryKey: ["overview"] });
    await waitFor(() => expect(screen.getByRole("button", { name: /hosts\.view_attention/ })).toHaveTextContent("0"));
    expect(screen.getByRole("button", { name: /hosts\.view_attention/ })).toHaveAttribute("aria-pressed", "true");
  });

  it("drops the bulk bar when a search takes the picked host off the list", async () => {
    const user = userEvent.setup();
    mount();
    const boxes = await screen.findAllByRole("checkbox", { name: "bulk.select" });
    await user.click(boxes[0] as HTMLElement);
    expect(await screen.findByRole("region", { name: "bulk.title" })).toBeInTheDocument();
    await user.type(screen.getByRole("searchbox"), "zzz-nothing");
    await waitFor(() => expect(screen.queryByRole("region", { name: "bulk.title" })).toBeNull());
  });
});

describe("Hosts when a refresh fails", () => {
  it("keeps the list it has, and says it could not load only when there is none", async () => {
    const qc = mount();
    await screen.findAllByText("web1");
    getMock.mockImplementation((path: string) => (path === "/overview" ? Promise.reject(new ApiError(500, "internal", "boom")) : Promise.resolve([])));
    await qc.invalidateQueries({ queryKey: ["overview"] });
    await waitFor(() => expect(qc.getQueryState(["overview"])?.status).toBe("error"));
    expect(screen.getAllByText("web1").length).toBeGreaterThan(0);
    expect(screen.queryByText("overview.load_failed")).toBeNull();
  });

  it("says it could not load when it never had the list", async () => {
    getMock.mockImplementation((path: string) => (path === "/overview" ? Promise.reject(new ApiError(500, "internal", "boom")) : Promise.resolve([])));
    mount();
    expect(await screen.findByText("overview.load_failed")).toBeInTheDocument();
  });
});
