// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
const postMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  post: (...a: unknown[]) => postMock(...a),
}));

import MySettings from "./MySettings";

afterEach(cleanup);

beforeEach(() => {
  getMock.mockReset();
  postMock.mockReset();
  getMock.mockImplementation((path: string) => {
    if (path === "/me") return Promise.resolve({ id: 1, username: "admin", role: "admin", kind: "user", language: "en", utc: false, must_change_password: false, disabled: false, version: 1 });
    if (path === "/me/telegram") return Promise.resolve({ linked: false, channel: false });
    if (path === "/me/sessions") return Promise.resolve([]);
    if (path === "/me/two-factor") return Promise.resolve({ enabled: false, required: false, recovery_codes_left: 0 });
    return Promise.resolve({});
  });
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/settings/me", element: <MySettings /> }], { initialEntries: ["/settings/me"] });
  return render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("MySettings password double submit", () => {
  it("disables the submit button and sends only one password change while busy", async () => {
    let finish!: (v: Record<string, unknown>) => void;
    postMock.mockImplementationOnce(
      () =>
        new Promise<Record<string, unknown>>((resolve) => {
          finish = resolve;
        }),
    );
    const user = userEvent.setup();
    mount();

    const current = await screen.findByLabelText("password.current");
    await user.type(current, "old-password-123");
    await user.type(screen.getByLabelText("password.new"), "new-password-1234");
    await user.type(screen.getByLabelText("password.confirm"), "new-password-1234");

    const btn = screen.getByRole("button", { name: "password.submit" });
    const form = btn.closest("form") as HTMLFormElement;
    fireEvent.submit(form);
    fireEvent.submit(form);

    await waitFor(() => expect(btn).toBeDisabled());
    expect(btn).toHaveAttribute("aria-busy", "true");
    expect(postMock).toHaveBeenCalledTimes(1);

    finish({});
    await waitFor(() => expect(btn).toBeEnabled());
    expect(screen.getByText("settings.password_changed")).toBeInTheDocument();
  });
});

describe("MySettings after the password changed", () => {
  it("asks for the user again, so the next save carries the version the change raised", async () => {
    postMock.mockResolvedValue({});
    const user = userEvent.setup();
    mount();
    await user.type(await screen.findByLabelText("password.current"), "old-password-123");
    await user.type(screen.getByLabelText("password.new"), "new-password-1234");
    await user.type(screen.getByLabelText("password.confirm"), "new-password-1234");
    await user.click(screen.getByRole("button", { name: "password.submit" }));
    expect(await screen.findByText("settings.password_changed")).toBeInTheDocument();
    await waitFor(() => expect(getMock.mock.calls.filter((c) => c[0] === "/me")).toHaveLength(2));
  });
});
