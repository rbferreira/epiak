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

import Users from "./Users";

afterEach(cleanup);

const alex = { id: 2, username: "alex", role: "operator", disabled: false, two_factor: false, version: 1 };
let users: unknown[];

beforeEach(() => {
  getMock.mockReset();
  patchMock.mockReset();
  users = [alex];
  getMock.mockImplementation((path: string) => {
    if (path === "/users") return Promise.resolve(users);
    if (path === "/settings/two-factor") return Promise.resolve({ policy: "off" });
    if (path === "/me") return Promise.resolve({ id: 1, username: "admin", role: "admin", kind: "user", must_change_password: false, disabled: false, version: 1 });
    return Promise.resolve({});
  });
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/settings/users", element: <Users /> }], { initialEntries: ["/settings/users"] });
  return render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("Settings › Users, a version conflict", () => {
  it("shows what changed and lets the person keep theirs or save over it", async () => {
    patchMock.mockRejectedValueOnce(new ApiError(409, "version_conflict", "Changed")).mockResolvedValueOnce({ ...alex, role: "admin", version: 3 });
    const user = userEvent.setup();
    mount();

    await user.click(await screen.findByRole("button", { name: "checkform.edit" }));
    await user.selectOptions(screen.getByLabelText("users.role"), "admin");
    users = [{ ...alex, role: "viewer", version: 2 }];
    await user.click(screen.getByRole("button", { name: "form.save" }));

    expect(await screen.findByText("form.conflict_title")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "form.conflict_overwrite" }));
    await user.click(screen.getByRole("button", { name: "form.save" }));
    await waitFor(() => expect(patchMock).toHaveBeenLastCalledWith("/users/2", { role: "admin" }, { ifMatch: 2 }));
  });
});
