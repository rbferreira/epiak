// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactElement } from "react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../api/client";

const getMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));

import Check from "./Check";
import Host from "./Host";

afterEach(cleanup);
beforeEach(() => getMock.mockReset());

// The page's own request fails with this status; every other one answers with an empty list.
function answer(path: string, status: number) {
  getMock.mockImplementation((p: string) => (p === path ? Promise.reject(new ApiError(status, "failed", "boom")) : Promise.resolve([])));
}

function mount(path: string, element: ReactElement, route: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: route, element }], { initialEntries: [path] });
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("Host and Check that cannot be had", () => {
  it("says a host does not exist only for a 404, and otherwise that it could not load, with a retry", async () => {
    answer("/hosts/web1", 404);
    mount("/hosts/web1", <Host />, "/hosts/:name");
    expect(await screen.findByText("host.not_found")).toBeInTheDocument();
    cleanup();

    answer("/hosts/web1", 500);
    mount("/hosts/web1", <Host />, "/hosts/:name");
    expect(await screen.findByText("host.load_failed")).toBeInTheDocument();
    expect(screen.queryByText("host.not_found")).toBeNull();
    const before = getMock.mock.calls.length;
    await userEvent.setup().click(screen.getByRole("button", { name: "common.retry" }));
    expect(getMock.mock.calls.length).toBeGreaterThan(before);
  });

  it("does the same for a check", async () => {
    answer("/checks/7", 500);
    mount("/checks/7", <Check />, "/checks/:id");
    expect(await screen.findByText("check.load_failed")).toBeInTheDocument();
    expect(screen.queryByText("check.not_found")).toBeNull();
    cleanup();

    answer("/checks/7", 404);
    mount("/checks/7", <Check />, "/checks/:id");
    expect(await screen.findByText("check.not_found")).toBeInTheDocument();
  });
});
