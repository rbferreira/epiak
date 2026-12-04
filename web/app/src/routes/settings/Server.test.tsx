// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../api/client";

const getMock = vi.fn();
const patchMock = vi.fn();
const putMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  patch: (...a: unknown[]) => patchMock(...a),
  put: (...a: unknown[]) => putMock(...a),
}));

import Server from "./Server";

const baseSettings = {
  version: 3,
  public_url: "https://epiak.example.com",
  agent_url: "",
  timezone: "UTC",
  raw_retention_days: 14,
  total_retention_days: 365,
  history_retention_days: 180,
  check_retry_s: 15,
  flap_changes: 5,
  flap_window_s: 600,
  flap_quiet_s: 600,
  reminder_critical_s: 1800,
  reminder_high_s: 3600,
  blip_count: 5,
  blip_window_s: 300,
  blip_severity: "medium",
  escalation_count: 0,
  escalation_window_s: 86400,
  vantage_hosts: [],
  knowledge_draft_threshold_s: 0,
  default_series_limit: 5000,
  query_timeout_s: 30,
  query_max_samples: 50_000_000,
  query_concurrency: 4,
  agent_auto_update: true,
  ports_probe: false,
  remote_write_enabled: false,
  remote_write_series_cap: 10_000,
  telegram_ack_linked_only: false,
  self_profile: "standard",
  heartbeat_enabled: false,
  has_heartbeat_url: false,
  heartbeat_interval_s: 300,
};

afterEach(() => cleanup());

beforeEach(() => {
  getMock.mockReset();
  patchMock.mockReset();
  putMock.mockReset();
  getMock.mockImplementation((path: string) => {
    if (path === "/settings") return Promise.resolve(baseSettings);
    if (path === "/settings/two-factor") return Promise.resolve({ policy: "off" });
    if (path === "/me") return Promise.resolve({ username: "admin", role: "admin", kind: "user", two_factor: true });
    if (path === "/status") return Promise.resolve({ storage: {}, trusted_proxies: [] });
    if (path === "/remote-write") return Promise.resolve({ enabled: false, series_cap: 10_000, sources: [] });
    return Promise.resolve({});
  });
  patchMock.mockResolvedValue({ ...baseSettings, version: 4, public_url: "https://status.example.com" });
  putMock.mockResolvedValue({ policy: "admins" });
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter(
    [
      { path: "/settings/server", element: <Server /> },
      { path: "/settings", element: <div>settings index</div> },
    ],
    { initialEntries: ["/settings/server"] },
  );
  const view = render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { ...view, router };
}

describe("Settings › Server SaveBar", () => {
  it("renders a single Save button covering both server settings and two-factor policy", async () => {
    mount();
    await waitFor(() => expect(screen.getByRole("radio", { name: /policy\.admins/ })).toBeInTheDocument());
    const saveButtons = screen.getAllByRole("button", { name: "form.save" });
    expect(saveButtons).toHaveLength(1);
    expect(saveButtons[0]).toBeDisabled();
  });

  it("keeps the saved two-factor policy radio selected while the invalidated query refetches", async () => {
    let policyFetches = 0;
    getMock.mockImplementation((path: string) => {
      if (path === "/settings") return Promise.resolve(baseSettings);
      if (path === "/settings/two-factor") {
        policyFetches++;
        // First fetch resolves to "off"; post-save refetch stays pending to verify no fallback flicker.
        return policyFetches === 1 ? Promise.resolve({ policy: "off" }) : new Promise(() => {});
      }
      if (path === "/me") return Promise.resolve({ username: "admin", role: "admin", kind: "user", two_factor: true });
      if (path === "/status") return Promise.resolve({ storage: {}, trusted_proxies: [] });
      if (path === "/remote-write") return Promise.resolve({ enabled: false, series_cap: 10_000, sources: [] });
      return Promise.resolve({});
    });
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(screen.getByRole("radio", { name: /policy\.admins/ })).toBeInTheDocument());
    await user.click(screen.getByRole("radio", { name: /policy\.admins/ }));
    await user.click(screen.getByRole("button", { name: "form.save" }));
    await waitFor(() => expect(putMock).toHaveBeenCalledWith("/settings/two-factor", { policy: "admins" }));
    await waitFor(() => expect(screen.getByText("form.saved")).toBeInTheDocument());
    expect(screen.getByRole("radio", { name: /policy\.admins/ })).toBeChecked();
    expect(patchMock).not.toHaveBeenCalled();
  });

  it("saves general settings through PATCH /settings without calling PUT /settings/two-factor", async () => {
    const user = userEvent.setup();
    mount();
    const url = await screen.findByLabelText("server.field.public_url");
    await user.clear(url);
    await user.type(url, "https://status.example.com");
    await user.click(screen.getByRole("button", { name: "form.save" }));
    await waitFor(() => expect(patchMock).toHaveBeenCalledWith("/settings", { public_url: "https://status.example.com" }, { ifMatch: 3 }));
    expect(putMock).not.toHaveBeenCalled();
  });

  it("disables form fields while saving so edits cannot race an open re-authentication prompt", async () => {
    let finishPut!: () => void;
    putMock.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finishPut = () => resolve({ policy: "admins" });
        }),
    );
    const user = userEvent.setup();
    mount();
    const url = await screen.findByLabelText("server.field.public_url");
    await waitFor(() => expect(screen.getByRole("radio", { name: /policy\.admins/ })).toBeInTheDocument());
    await user.click(screen.getByRole("radio", { name: /policy\.admins/ }));
    await user.click(screen.getByRole("button", { name: "form.save" }));
    await waitFor(() => expect(url).toBeDisabled());
    expect(screen.getByRole("radio", { name: /policy\.admins/ })).toBeDisabled();
    finishPut();
    await waitFor(() => expect(url).toBeEnabled());
  });

  it("runs PUT /settings/two-factor before PATCH /settings when both parts are dirty", async () => {
    const order: string[] = [];
    putMock.mockImplementationOnce(async () => {
      order.push("PUT");
      return { policy: "admins" };
    });
    patchMock.mockImplementationOnce(async () => {
      order.push("PATCH");
      return { ...baseSettings, version: 4, public_url: "https://status.example.com" };
    });
    const user = userEvent.setup();
    mount();
    const url = await screen.findByLabelText("server.field.public_url");
    await waitFor(() => expect(screen.getByRole("radio", { name: /policy\.admins/ })).toBeInTheDocument());
    await user.clear(url);
    await user.type(url, "https://status.example.com");
    await user.click(screen.getByRole("radio", { name: /policy\.admins/ }));
    await user.click(screen.getByRole("button", { name: "form.save" }));
    await waitFor(() => expect(screen.getByText("form.saved")).toBeInTheDocument());
    expect(order).toEqual(["PUT", "PATCH"]);
  });

  it("stops before PATCH /settings if PUT /settings/two-factor fails, and Discard reverts both", async () => {
    putMock.mockRejectedValueOnce(new ApiError(400, "two_factor_required", "Enable two-factor first"));
    const user = userEvent.setup();
    mount();
    const url = await screen.findByLabelText("server.field.public_url");
    await waitFor(() => expect(screen.getByRole("radio", { name: /policy\.admins/ })).toBeInTheDocument());
    await user.clear(url);
    await user.type(url, "https://status.example.com");
    await user.click(screen.getByRole("radio", { name: /policy\.admins/ }));
    await user.click(screen.getByRole("button", { name: "form.save" }));
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("Enable two-factor first"));
    expect(patchMock).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "form.discard" }));
    expect(screen.getByRole("radio", { name: /policy\.off/ })).toBeChecked();
    expect(url).toHaveValue("https://epiak.example.com");
  });

  it("leaves the form dirty without Saved when PATCH fails after a successful PUT, and retry does not repeat PUT", async () => {
    let policyValue = "off";
    getMock.mockImplementation((path: string) => {
      if (path === "/settings") return Promise.resolve(baseSettings);
      if (path === "/settings/two-factor") return Promise.resolve({ policy: policyValue });
      if (path === "/me") return Promise.resolve({ username: "admin", role: "admin", kind: "user", two_factor: true });
      if (path === "/status") return Promise.resolve({ storage: {}, trusted_proxies: [] });
      if (path === "/remote-write") return Promise.resolve({ enabled: false, series_cap: 10_000, sources: [] });
      return Promise.resolve({});
    });
    putMock.mockImplementationOnce(async () => {
      policyValue = "admins";
      return { policy: "admins" };
    });
    patchMock.mockRejectedValueOnce(new ApiError(400, "invalid_url", "Bad public address"));

    const user = userEvent.setup();
    mount();
    const url = await screen.findByLabelText("server.field.public_url");
    await waitFor(() => expect(screen.getByRole("radio", { name: /policy\.admins/ })).toBeInTheDocument());
    await user.clear(url);
    await user.type(url, "not-a-url");
    await user.click(screen.getByRole("radio", { name: /policy\.admins/ }));
    await user.click(screen.getByRole("button", { name: "form.save" }));

    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("Bad public address"));
    expect(putMock).toHaveBeenCalledTimes(1);
    expect(patchMock).toHaveBeenCalledTimes(1);
    expect(screen.queryByText("form.saved")).toBeNull();
    expect(screen.getByRole("radio", { name: /policy\.admins/ })).toBeChecked();
    expect(screen.getByRole("button", { name: "form.save" })).toBeEnabled();

    // Fix the address and retry: PATCH runs again, PUT is not repeated.
    await user.clear(url);
    await user.type(url, "https://status.example.com");
    await user.click(screen.getByRole("button", { name: "form.save" }));
    await waitFor(() => expect(screen.getByText("form.saved")).toBeInTheDocument());
    expect(putMock).toHaveBeenCalledTimes(1);
    expect(patchMock).toHaveBeenCalledTimes(2);
  });

  it("tells an administrator who saves Nobody that they may now turn their own off, and nothing else", async () => {
    getMock.mockImplementation((path: string) => {
      if (path === "/settings") return Promise.resolve(baseSettings);
      if (path === "/settings/two-factor") return Promise.resolve({ policy: "admins" });
      if (path === "/me") return Promise.resolve({ username: "admin", role: "admin", kind: "user", two_factor: true });
      if (path === "/status") return Promise.resolve({ storage: {}, trusted_proxies: [] });
      if (path === "/remote-write") return Promise.resolve({ enabled: false, series_cap: 10_000, sources: [] });
      return Promise.resolve({});
    });
    putMock.mockResolvedValue({ policy: "off" });
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(screen.getByRole("radio", { name: /policy\.off/ })).toBeInTheDocument());
    expect(screen.queryByText(/policy\.off_yours/)).toBeNull();
    await user.click(screen.getByRole("radio", { name: /policy\.off/ }));
    await user.click(screen.getByRole("button", { name: "form.save" }));
    await waitFor(() => expect(putMock).toHaveBeenCalledWith("/settings/two-factor", { policy: "off" }));
    expect(await screen.findByText(/policy\.off_yours/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "policy.turn_off_mine" })).toHaveAttribute("href", "/settings/me#security");
    // Only the policy was written: nobody's two-factor was touched by the change.
    expect(putMock).toHaveBeenCalledTimes(1);
  });

  it("says nothing of turning off when the saved choice still covers administrators", async () => {
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(screen.getByRole("radio", { name: /policy\.admins/ })).toBeInTheDocument());
    await user.click(screen.getByRole("radio", { name: /policy\.admins/ }));
    await user.click(screen.getByRole("button", { name: "form.save" }));
    await waitFor(() => expect(screen.getByText("form.saved")).toBeInTheDocument());
    expect(screen.queryByText(/policy\.off_yours/)).toBeNull();
  });

  it("triggers the unsaved-changes guard on a policy-only change", async () => {
    const user = userEvent.setup();
    const { router } = mount();
    await waitFor(() => expect(screen.getByRole("radio", { name: /policy\.admins/ })).toBeInTheDocument());
    await user.click(screen.getByRole("radio", { name: /policy\.admins/ }));
    await act(async () => {
      await router.navigate("/settings");
    });
    await waitFor(() => expect(screen.getByRole("dialog")).toHaveTextContent("form.leave_title"));
  });
});

describe("Server when the settings cannot be read", () => {
  it("says so instead of waiting for ever", async () => {
    getMock.mockImplementation(() => Promise.reject(new ApiError(500, "internal", "boom")));
    mount();
    expect(await screen.findByRole("alert")).toBeTruthy();
  });
});
