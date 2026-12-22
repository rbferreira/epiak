// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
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

import Maintenance from "./Maintenance";

afterEach(cleanup);

const running = {
  id: 3,
  object: "host:web1",
  kind: "once",
  starts_at: "2026-12-21T10:00:00Z",
  ends_at: "2099-01-01T10:00:00Z",
  note: "",
  version: 2,
  active_now: true,
};

beforeEach(() => {
  getMock.mockReset();
  patchMock.mockReset();
  getMock.mockImplementation((path: string) => Promise.resolve(path === "/maintenance" ? [running] : []));
  patchMock.mockResolvedValue({ ...running, active_now: false });
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/settings/maintenance", element: <Maintenance /> }], { initialEntries: ["/settings/maintenance"] });
  return render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("Settings › Maintenance, End now", () => {
  it("asks the server to end a one-off window, never writing a time from this browser's clock", async () => {
    const user = userEvent.setup();
    mount();
    await user.click(await screen.findByRole("button", { name: "maintenance.end_now" }));
    await waitFor(() => expect(patchMock).toHaveBeenCalledWith("/maintenance/3", { active: false }, { ifMatch: 2 }));
  });
});

describe("Settings › Maintenance, a version conflict", () => {
  it("offers the other version, and saves over it on request", async () => {
    const weekly = { id: 5, object: "host:web1", kind: "weekly", weekdays: ["sun"], local_start: "02:00", duration_s: 3600, note: "", version: 1, next_start: "2099-01-04T02:00:00Z" };
    let list = [weekly];
    getMock.mockImplementation((path: string) => Promise.resolve(path === "/maintenance" ? list : path === "/maintenance/preview" ? { runs: [] } : []));
    patchMock.mockReset();
    patchMock.mockRejectedValueOnce(new ApiError(409, "version_conflict", "Changed")).mockResolvedValueOnce({ ...weekly, note: "mine", version: 3 });
    const user = userEvent.setup();
    mount();
    await user.click(await screen.findByRole("button", { name: "checkform.edit" }));
    list = [{ ...weekly, note: "theirs", version: 2 }];
    await user.type(screen.getByLabelText("maintenance.note"), "mine");
    await user.click(screen.getByRole("button", { name: "form.save" }));
    expect(await screen.findByText("form.conflict_title")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "form.conflict_overwrite" }));
    await user.click(screen.getByRole("button", { name: "form.save" }));
    await waitFor(() => expect(patchMock).toHaveBeenLastCalledWith("/maintenance/5", expect.objectContaining({ note: "mine" }), { ifMatch: 2 }));
  });
});

describe("Settings › Maintenance, a monthly window", () => {
  it("keeps an emptied day of the month empty and says it needs a value, never 0", async () => {
    const monthly = { id: 6, object: "host:web1", kind: "monthly", month_day: 15, local_start: "02:00", duration_s: 3600, note: "", version: 1, next_start: "2099-01-15T02:00:00Z" };
    getMock.mockImplementation((path: string) => Promise.resolve(path === "/maintenance" ? [monthly] : path === "/maintenance/preview" ? { runs: [] } : []));
    const user = userEvent.setup();
    mount();
    await user.click(await screen.findByRole("button", { name: "checkform.edit" }));
    const day = screen.getByLabelText("maintenance.month_day_field");
    await user.clear(day);
    expect(day).toHaveValue(null);
    expect(screen.getByText("form.required")).toBeInTheDocument();
  });
});
