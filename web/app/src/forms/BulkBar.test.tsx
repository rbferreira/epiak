// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../api/client";

const getMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));
vi.mock("../api/session", () => ({ useMe: () => ({ data: { username: "ad", role: "admin", kind: "user" } }), can: () => true }));
vi.mock("../api/labels", () => ({ useLabels: () => ({ data: { palette: [], labels: [] } }) }));

import { BulkBar } from "./BulkBar";

afterEach(cleanup);
beforeEach(() => {
  getMock.mockReset();
});

function mount() {
  const router = createMemoryRouter(
    [
      { path: "/", element: <BulkBar selected={[{ key: "host:web1", name: "web1" }]} onDone={() => {}} /> },
      { path: "/elsewhere", element: <p>elsewhere</p> },
    ],
    { initialEntries: ["/"] },
  );
  render(
    <QueryClientProvider client={new QueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return router;
}

async function startEndingMaintenance() {
  const user = userEvent.setup();
  await user.selectOptions(screen.getByLabelText("bulk.action"), "end_maintenance");
  await user.click(screen.getByRole("button", { name: /bulk.apply/ }));
}

describe("BulkBar", () => {
  it("tells what the server answered when the maintenance windows cannot be read", async () => {
    getMock.mockRejectedValue(new ApiError(403, "forbidden", "You may not read windows"));
    mount();
    await startEndingMaintenance();
    expect(await screen.findByText("You may not read windows")).toBeInTheDocument();
    expect(screen.queryByText("common.network_error")).toBeNull();
  });

  it("asks before the screen is left while a run is going", async () => {
    getMock.mockReturnValue(new Promise(() => {})); // the run never ends
    const router = mount();
    await startEndingMaintenance();
    await act(async () => {
      void router.navigate("/elsewhere");
    });
    expect(await screen.findByText("bulk.leave_title")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/");
  });
});
