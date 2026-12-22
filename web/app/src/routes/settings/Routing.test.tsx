// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../api/client";

const getMock = vi.fn();
const putMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  put: (...a: unknown[]) => putMock(...a),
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

describe("Routing form when data arrives", () => {
  function mountWithClient() {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const router = createMemoryRouter([{ path: "/settings/routing", element: <Routing /> }], { initialEntries: ["/settings/routing"] });
    render(
      <QueryClientProvider client={qc}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    return qc;
  }

  it("says Saved after Save, though the list is read again", async () => {
    getMock.mockImplementation((path: string) => Promise.resolve(path === "/routing" ? view : []));
    putMock.mockResolvedValue({ ...view, rules: [{ severities: [], labels: {}, channels: [], on_call: [] }] });
    const user = userEvent.setup();
    mountWithClient();
    await user.click(await screen.findByRole("button", { name: "routing.add_rule" }));
    await user.click(screen.getByRole("button", { name: "form.save" }));
    expect(await screen.findByText("form.saved")).toBeInTheDocument();
  });

  it("keeps an unsaved rule when the same list is read again", async () => {
    getMock.mockImplementation((path: string) => Promise.resolve(path === "/routing" ? { ...view, on_call: [] } : []));
    const user = userEvent.setup();
    const qc = mountWithClient();
    await user.click(await screen.findByRole("button", { name: "routing.add_rule" }));
    expect(screen.getAllByRole("group", { name: "routing.rule_n" })).toHaveLength(1);
    await act(async () => {
      await qc.invalidateQueries({ queryKey: ["routing"] });
    });
    expect(screen.getAllByRole("group", { name: "routing.rule_n" })).toHaveLength(1);
  });
});
