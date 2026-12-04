// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../api/client";

vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: () => Promise.reject(new ApiError(500, "internal", "boom")),
}));

import Incidents from "./Incidents";

afterEach(cleanup);

describe("Incidents when the requests fail", () => {
  it("says it could not load, never that nothing is open", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const router = createMemoryRouter([{ path: "/incidents", element: <Incidents /> }], { initialEntries: ["/incidents"] });
    render(
      <QueryClientProvider client={qc}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    expect(await screen.findByText("common.load_failed")).toBeTruthy();
    expect(screen.queryByText("incidents.none_open")).toBeNull();
  });
});
