// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
const putMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  put: (...a: unknown[]) => putMock(...a),
}));

import Discovery from "./Discovery";

afterEach(cleanup);

const settings = {
  pace: "normal",
  port_list: "short",
  extra_ports: [],
  version: 1,
  port_count: 25,
  rate: 50,
  wait_s: 1,
  oui_enabled: false,
  passive_enabled: false,
  passive_supported: false,
  oui: { url: "", updated_at: null, entries: 0, error_at: null },
};

beforeEach(() => {
  getMock.mockReset();
  putMock.mockReset();
});

describe("Settings › Discovery pace", () => {
  it("keeps the saved value while the list is read again", async () => {
    let stale = false;
    getMock.mockImplementation((path: string) => {
      if (path === "/settings/discovery") return stale ? new Promise(() => {}) : Promise.resolve(settings);
      if (path === "/discovery/ranges") return Promise.resolve({ ranges: [] });
      if (path === "/discovery/status") return Promise.resolve({ running: false, queue: [], agents: [] });
      return Promise.resolve({ rules: [], exclusions: [], max: 256, agents: [] });
    });
    putMock.mockImplementation(async () => {
      stale = true; // the read after the save has not come back yet
      return { ...settings, pace: "fast", version: 2 };
    });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const router = createMemoryRouter([{ path: "/settings/discovery", element: <Discovery /> }], { initialEntries: ["/settings/discovery"] });
    const user = userEvent.setup();
    render(
      <QueryClientProvider client={qc}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    await user.selectOptions(await screen.findByLabelText("discovery.field_pace"), "fast");
    await user.click(screen.getByRole("button", { name: "form.save" }));
    expect(await screen.findByText("form.saved")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByLabelText("discovery.field_pace")).toHaveValue("fast"));
  });
});
