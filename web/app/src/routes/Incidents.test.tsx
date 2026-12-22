// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../api/client";

const getMock = vi.hoisted(() => vi.fn());
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: getMock,
}));

import Incidents from "./Incidents";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  getMock.mockReset();
});

function show(initial = "/incidents") {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/incidents", element: <Incidents /> }], { initialEntries: [initial] });
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return qc;
}

describe("Incidents when the requests fail", () => {
  it("says it could not load, never that nothing is open", async () => {
    getMock.mockRejectedValue(new ApiError(500, "internal", "boom"));
    show();
    expect(await screen.findByText("common.load_failed")).toBeTruthy();
    expect(screen.queryByText("incidents.none_open")).toBeNull();
  });
});

describe("Incidents left open", () => {
  it("asks for the period under one query as the minutes go by, so nothing goes back to loading", async () => {
    vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"] });
    getMock.mockResolvedValue([]);
    const qc = show("/incidents?view=resolved");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(61_000);
    });
    expect(qc.getQueryCache().findAll({ queryKey: ["incidents", "resolved"] })).toHaveLength(1);
  });
});
