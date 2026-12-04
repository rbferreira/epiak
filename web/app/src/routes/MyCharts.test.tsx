// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../api/client";

const getMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));

import MyCharts from "./MyCharts";

afterEach(cleanup);

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/charts/mine", element: <MyCharts /> }], { initialEntries: ["/charts/mine"] });
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

const pinned = { id: 1, title: "CPU of web1", kind: "host", host: "web1", chart: "cpu", period: "1h", version: 1 };

describe("MyCharts", () => {
  it("waits for the host before calling a chart gone, then offers Unpin beside it", async () => {
    const answers: ((v: unknown) => void)[] = [];
    getMock.mockImplementation((path: string) => {
      if (path === "/me/charts") return Promise.resolve([pinned]);
      if (path === "/hosts/web1") return new Promise((r) => answers.push(r));
      return Promise.resolve({});
    });
    mount();
    await waitFor(() => expect(answers.length).toBeGreaterThan(0));
    expect(screen.getByText("common.loading")).toBeTruthy();
    expect(screen.queryByText("mycharts.gone")).toBeNull();
    answers.forEach((a) => a({ charts: [] }));
    expect(await screen.findByText("mycharts.gone")).toBeTruthy();
    expect(screen.getByRole("button", { name: "mycharts.remove" })).toBeTruthy();
  });
  it("says the host could not be read, not that the chart is gone, when the request failed", async () => {
    getMock.mockImplementation((path: string) => {
      if (path === "/me/charts") return Promise.resolve([pinned]);
      if (path === "/hosts/web1") return Promise.reject(new ApiError(500, "internal", "boom"));
      return Promise.resolve({});
    });
    mount();
    expect(await screen.findByText("common.load_failed")).toBeTruthy();
    expect(screen.queryByText("mycharts.gone")).toBeNull();
  });
});
