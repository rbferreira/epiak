// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../api/client";

const getMock = vi.fn();
const patchMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  patch: (...a: unknown[]) => patchMock(...a),
}));

import Thresholds from "./Thresholds";

afterEach(cleanup);

const limit = {
  id: 4,
  package: "linux",
  key: "cpu_high",
  op: ">",
  value: 90,
  unit: "percent",
  for_s: 300,
  severity: "medium",
  enabled: true,
  version: 1,
  defaults: { value: 90, for_s: 300, severity: "medium" },
};

beforeEach(() => {
  getMock.mockReset();
  patchMock.mockReset();
  getMock.mockImplementation((path: string) => {
    if (path === "/thresholds") return Promise.resolve([limit]);
    if (path === "/thresholds/4") return Promise.resolve({ ...limit, value: 80, version: 2 });
    return Promise.resolve(path.includes("backtest") ? { estimated_incidents: 0, real_incidents: 0, series_truncated: false } : []);
  });
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/settings/thresholds", element: <Thresholds /> }], { initialEntries: ["/settings/thresholds"] });
  return render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("Thresholds", () => {
  it("shows the other version after a conflict, with a way to keep one", async () => {
    patchMock.mockRejectedValueOnce(new ApiError(409, "version_conflict", "Changed"));
    const user = userEvent.setup();
    mount();
    const buttons = await screen.findAllByRole("button", { name: "hostthresholds.change" });
    await user.click(buttons[0] as HTMLElement);
    await user.selectOptions(screen.getByLabelText("checkform.severity"), "critical");
    await user.click(screen.getByRole("button", { name: "form.save" }));
    expect(await screen.findByText("form.conflict_title")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "form.conflict_reload" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "form.conflict_overwrite" })).toBeInTheDocument();
  });

  it("does not turn an emptied value into 0, and does not save it", async () => {
    const user = userEvent.setup();
    mount();
    const buttons = await screen.findAllByRole("button", { name: "hostthresholds.change" });
    await user.click(buttons[0] as HTMLElement);
    const value = screen.getByLabelText("thresholds.value");
    await user.clear(value);
    expect(value).toHaveValue(null);
    expect(screen.getByText("form.required")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "form.save" })).toBeDisabled();
  });
});
