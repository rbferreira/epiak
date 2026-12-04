// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../api/client";

const getMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));

import Routing from "./Routing";

afterEach(cleanup);

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/settings/routing", element: <Routing /> }], { initialEntries: ["/settings/routing"] });
  return render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

const view = { rules: [], schedules: [], on_call: [] };

describe("Routing when its requests fail", () => {
  it("says the users could not be read, for an admin, and keeps the form", async () => {
    getMock.mockImplementation((path: string) =>
      path === "/users" ? Promise.reject(new ApiError(500, "internal", "boom")) : Promise.resolve(path === "/routing" ? view : []),
    );
    const { container } = mount();
    expect(await screen.findByText("common.load_failed")).toBeTruthy();
    await waitFor(() => expect(container.querySelector("form")).not.toBeNull());
  });
  it("says nothing to a viewer, who may not list the users", async () => {
    getMock.mockImplementation((path: string) =>
      path === "/users" ? Promise.reject(new ApiError(403, "forbidden", "no")) : Promise.resolve(path === "/routing" ? view : []),
    );
    const { container } = mount();
    await waitFor(() => expect(container.querySelector("form")).not.toBeNull());
    expect(screen.queryByText("common.load_failed")).toBeNull();
  });
  it("shows the failure instead of loading for ever", async () => {
    getMock.mockImplementation(() => Promise.reject(new ApiError(500, "internal", "boom")));
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const router = createMemoryRouter([{ path: "/settings/routing", element: <Routing /> }], { initialEntries: ["/settings/routing"] });
    render(
      <QueryClientProvider client={qc}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    expect((await screen.findAllByText("common.load_failed")).length).toBeGreaterThan(0);
  });
});
