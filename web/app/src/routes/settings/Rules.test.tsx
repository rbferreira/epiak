// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, Link, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../api/client";

const getMock = vi.fn();
const patchMock = vi.fn();
const delMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  patch: (...a: unknown[]) => patchMock(...a),
  del: (...a: unknown[]) => delMock(...a),
}));

import { Rules } from "./Rules";

afterEach(cleanup);

const rule = { id: 7, name: "disk growth", expr: "up == 0", for_s: 60, severity: "medium", labels: {}, enabled: true, version: 1 };

beforeEach(() => {
  getMock.mockReset();
  patchMock.mockReset();
  delMock.mockReset();
  getMock.mockImplementation((path: string) => Promise.resolve(path === "/alert-rules" ? [rule] : path === "/alert-rules/7" ? { ...rule, severity: "high", version: 2 } : []));
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter(
    [
      {
        path: "/",
        element: (
          <>
            <Link to="/away">away</Link>
            <Rules />
          </>
        ),
      },
      { path: "/away", element: <p>elsewhere</p> },
    ],
    { initialEntries: ["/"] },
  );
  return render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("Rules", () => {
  it("offers the other version after a conflict, and saves over it on request", async () => {
    patchMock.mockRejectedValueOnce(new ApiError(409, "version_conflict", "Changed")).mockResolvedValueOnce({ ...rule, name: "disk fill", version: 3 });
    const user = userEvent.setup();
    mount();
    await user.click(await screen.findByRole("button", { name: "hostthresholds.change" }));
    const name = screen.getByLabelText("rules.name");
    await user.clear(name);
    await user.type(name, "disk fill");
    await user.click(screen.getByRole("button", { name: "form.save" }));
    expect(await screen.findByText("form.conflict_title")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "form.conflict_overwrite" }));
    await user.click(screen.getByRole("button", { name: "form.save" }));
    await waitFor(() => expect(patchMock).toHaveBeenLastCalledWith("/alert-rules/7", expect.objectContaining({ name: "disk fill" }), { ifMatch: 2 }));
  });

  it("asks before a half-edited rule is left behind by a click elsewhere", async () => {
    const user = userEvent.setup();
    mount();
    await user.click(await screen.findByRole("button", { name: "hostthresholds.change" }));
    await user.type(screen.getByLabelText("rules.name"), "!");
    await user.click(screen.getByRole("link", { name: "away" }));
    expect(await screen.findByText("form.leave_title")).toBeInTheDocument();
    expect(screen.queryByText("elsewhere")).toBeNull();
  });

  it("asks, saying what closes, before a rule is removed", async () => {
    delMock.mockResolvedValue(undefined);
    const user = userEvent.setup();
    mount();
    await user.click(await screen.findByRole("button", { name: "rules.delete" }));
    expect(screen.getByRole("dialog")).toHaveTextContent("rules.delete_incidents");
    expect(delMock).not.toHaveBeenCalled();
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "rules.delete" }));
    await waitFor(() => expect(delMock).toHaveBeenCalledWith("/alert-rules/7", { ifMatch: 1 }));
  });
});
