// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
const postMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  post: (...a: unknown[]) => postMock(...a),
}));

import { TwoFactorSection } from "./TwoFactor";

// answer sets the caller's role and their two-factor, as GET /me and GET /me/two-factor give them.
function answer(role: string, state: Record<string, unknown>) {
  getMock.mockImplementation((path: string) => {
    if (path === "/me") return Promise.resolve({ username: "u", role, kind: "user", two_factor: state.enabled });
    if (path === "/me/two-factor") return Promise.resolve({ recovery_codes_left: 8, ...state });
    return Promise.resolve({});
  });
}

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/", element: <TwoFactorSection /> }]);
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

afterEach(() => cleanup());
beforeEach(() => {
  getMock.mockReset();
  postMock.mockReset();
});

describe("TwoFactorSection, turning it off", () => {
  it("an administrator required by the policy sees the row, a disabled button, the reason and the way to change it", async () => {
    answer("admin", { enabled: true, required: true, policy: "admins" });
    mount();
    const button = await screen.findByRole("button", { name: "twofactor.turn_off" });
    expect(button).toBeDisabled();
    expect(screen.getByTestId("required-reason")).toHaveTextContent("twofactor.required_by_admins");
    expect(screen.getByRole("link", { name: "twofactor.change_policy" })).toHaveAttribute("href", "/settings/server#g-two-factor");
  });

  it("says everyone when the policy is everyone", async () => {
    answer("admin", { enabled: true, required: true, policy: "everyone" });
    mount();
    expect(await screen.findByTestId("required-reason")).toHaveTextContent("twofactor.required_by_everyone");
  });

  it("an operator required by the policy gets the reason and no link", async () => {
    answer("operator", { enabled: true, required: true, policy: "everyone" });
    mount();
    expect(await screen.findByRole("button", { name: "twofactor.turn_off" })).toBeDisabled();
    expect(screen.getByTestId("required-reason")).toHaveTextContent("twofactor.ask_admin");
    expect(screen.queryByRole("link", { name: "twofactor.change_policy" })).toBeNull();
  });

  it("when it is not required the button works as before", async () => {
    answer("admin", { enabled: true, required: false, policy: "off" });
    mount();
    expect(await screen.findByRole("button", { name: "twofactor.turn_off" })).toBeEnabled();
    expect(screen.queryByTestId("required-reason")).toBeNull();
    expect(screen.getByText("twofactor.turn_off_explain")).toBeInTheDocument();
  });
});

describe("TwoFactorSection, off", () => {
  it("an administrator with a password only sees the standing warning", async () => {
    answer("admin", { enabled: false, required: false, policy: "off" });
    mount();
    const warning = await screen.findByTestId("password-only-warning");
    expect(warning).toHaveTextContent(/twofactor.warning_mark/i);
    expect(warning).toHaveTextContent("twofactor.risk");
    expect(screen.queryByText("twofactor.off_explain")).toBeNull();
  });

  it("an operator keeps today's plain explanation", async () => {
    answer("operator", { enabled: false, required: false, policy: "off" });
    mount();
    expect(await screen.findByText("twofactor.off_explain")).toBeInTheDocument();
    expect(screen.queryByTestId("password-only-warning")).toBeNull();
  });
});

describe("TwoFactorSection, before it knows", () => {
  it("says it is loading while the state is on its way", async () => {
    getMock.mockReturnValue(new Promise(() => undefined));
    mount();
    expect(await screen.findByRole("status")).toHaveTextContent("common.loading");
  });

  it("says it could not load when the state cannot be read", async () => {
    getMock.mockRejectedValue(new Error("down"));
    mount();
    expect(await screen.findByRole("alert")).toHaveTextContent("common.load_failed");
  });
});

describe("TwoFactorSection, the question before turning it off", () => {
  it("stays open while the request runs and says in itself when it fails", async () => {
    answer("operator", { enabled: true, required: false, policy: "off" });
    postMock.mockRejectedValue(new Error("down"));
    mount();
    fireEvent.click(await screen.findByRole("button", { name: "twofactor.turn_off" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "twofactor.turn_off" }));
    expect(await within(dialog).findByRole("alert")).toBeInTheDocument();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });
});

describe("TwoFactor set-up", () => {
  it("ties a refused code to the code field", async () => {
    answer("operator", { enabled: false, required: false, policy: "off" });
    postMock.mockImplementation((path: string) =>
      path === "/me/two-factor/setup" ? Promise.resolve({ secret: "ABCD", uri: "otpauth://totp/x", server_time: "2026-12-22T10:00:00Z" }) : Promise.reject(new Error("no")),
    );
    mount();
    fireEvent.click(await screen.findByRole("button", { name: "twofactor.set_up" }));
    const code = await screen.findByLabelText("twofactor.confirm_code");
    fireEvent.change(code, { target: { value: "123456" } });
    fireEvent.submit(code.closest("form") as HTMLFormElement);
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(code).toBeInvalid();
    expect(code).toHaveAccessibleDescription("common.network_error");
  });
});
