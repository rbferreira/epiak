// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../api/client";

const getMock = vi.fn();
const putMock = vi.fn();
const patchMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  put: (...a: unknown[]) => putMock(...a),
  patch: (...a: unknown[]) => patchMock(...a),
}));

import Ai from "./Ai";

const baseProvider = {
  kind: "ollama" as const,
  base_url: "http://127.0.0.1:11434",
  model: "llama3.2",
  key_set: false,
  version: 1,
};

const baseCap = {
  month: "2026-12",
  used: 100,
  monthly_tokens: 1_000_000,
  percent: 0,
  state: "ok" as const,
  resets_at: "2027-01-01T00:00:00Z",
  version: 1,
};

const baseSettings = { mcp_enabled: false, version: 1 };

afterEach(cleanup);

beforeEach(() => {
  getMock.mockReset();
  putMock.mockReset();
  patchMock.mockReset();
});

function setupGets(overrides?: { provider?: () => unknown; cap?: () => unknown; settings?: () => unknown }) {
  getMock.mockImplementation((path: string) => {
    if (path === "/ai/provider") return Promise.resolve(overrides?.provider ? overrides.provider() : baseProvider);
    if (path === "/ai/features") return Promise.resolve([]);
    if (path === "/ai/cap") return Promise.resolve(overrides?.cap ? overrides.cap() : baseCap);
    if (path === "/ai/usage") return Promise.resolve({ month: "2026-12", features: [], last_failure: null });
    if (path === "/settings") return Promise.resolve(overrides?.settings ? overrides.settings() : baseSettings);
    if (path === "/me") return Promise.resolve({ id: 1, username: "admin", role: "admin", kind: "user", must_change_password: false, disabled: false, version: 1 });
    return Promise.resolve({});
  });
}

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/settings/ai", element: <Ai /> }], { initialEntries: ["/settings/ai"] });
  return render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("Settings › AI version conflicts", () => {
  it("shows Conflict for the provider form and sends the draft's updated version after Keep mine", async () => {
    let providerCalls = 0;
    setupGets({
      provider: () => (++providerCalls === 1 ? baseProvider : { ...baseProvider, model: "qwen2.5", version: 2 }),
    });
    putMock
      .mockRejectedValueOnce(new ApiError(409, "version_conflict", "Changed meanwhile"))
      .mockResolvedValueOnce({ ...baseProvider, model: "mistral", version: 3 });

    const user = userEvent.setup();
    mount();

    const model = await screen.findByLabelText("ai.model");
    await user.clear(model);
    await user.type(model, "mistral");
    await user.click(screen.getByRole("button", { name: "form.save" }));

    await waitFor(() => expect(screen.getByText("form.conflict_title")).toBeInTheDocument());
    expect(screen.getByText("qwen2.5")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "form.conflict_overwrite" }));
    expect(screen.queryByText("form.conflict_title")).toBeNull();

    await user.click(screen.getByRole("button", { name: "form.save" }));
    await waitFor(() =>
      expect(putMock).toHaveBeenLastCalledWith("/ai/provider", expect.objectContaining({ model: "mistral" }), { ifMatch: 2 }),
    );
  });

  it("shows Conflict for the monthly cap form and loads theirs on Reload", async () => {
    let capCalls = 0;
    setupGets({
      cap: () => (++capCalls === 1 ? baseCap : { ...baseCap, monthly_tokens: 3_000_000, version: 2 }),
    });
    putMock.mockRejectedValueOnce(new ApiError(409, "version_conflict", "Changed meanwhile"));

    const user = userEvent.setup();
    mount();

    const capInput = await screen.findByLabelText("ai.cap_field");
    await user.clear(capInput);
    await user.type(capInput, "2000000");
    await user.click(screen.getByRole("button", { name: "form.save" }));

    await waitFor(() => expect(screen.getByText("form.conflict_title")).toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: "form.conflict_reload" }));
    await waitFor(() => expect(capInput).toHaveValue(3_000_000));
  });

  it("shows Conflict for the MCP form", async () => {
    let settingsCalls = 0;
    setupGets({
      settings: () => (++settingsCalls === 1 ? baseSettings : { mcp_enabled: false, version: 2 }),
    });
    patchMock.mockRejectedValueOnce(new ApiError(409, "version_conflict", "Changed meanwhile"));

    const user = userEvent.setup();
    mount();

    const mcpToggle = await screen.findByRole("checkbox", { name: /ai\.mcp_on/ });
    await user.click(mcpToggle);
    await user.click(screen.getByRole("button", { name: "form.save" }));

    await waitFor(() => expect(screen.getByText("form.conflict_title")).toBeInTheDocument());
  });
});

describe("Settings › AI provider errors", () => {
  it("shows a refusal about the key beside Save when the kind has no key field", async () => {
    setupGets({ provider: () => ({ ...baseProvider, kind: "openai", base_url: "https://api.example.com/v1", key_set: true }) });
    putMock.mockRejectedValueOnce(new ApiError(400, "new_address_needs_key", "A new address needs its own key", { field: "key" }));

    const user = userEvent.setup();
    mount();

    await user.selectOptions(await screen.findByLabelText("ai.kind"), "ollama");
    const url = screen.getByLabelText("ai.base_url");
    await user.clear(url);
    await user.type(url, "http://192.0.2.5:11434/v1");
    await user.click(screen.getByRole("button", { name: "form.save" }));

    expect(await screen.findByText("A new address needs its own key")).toBeInTheDocument();
    expect(putMock).toHaveBeenCalledWith("/ai/provider", expect.objectContaining({ kind: "ollama", key: "" }), { ifMatch: 1 });
  });
});

describe("Settings › AI features", () => {
  it("takes the switch back off when raw metrics change after the request was shown", async () => {
    const feature = { feature: "probable_cause", enabled: false, model: "", raw_metrics: false, version: 1 };
    setupGets();
    getMock.mockImplementation((path: string) => {
      if (path === "/ai/provider") return Promise.resolve(baseProvider);
      if (path === "/ai/features") return Promise.resolve([feature]);
      if (path.startsWith("/ai/features/probable_cause/preview")) return Promise.resolve({ example: true, request: { metrics: [] } });
      if (path === "/ai/cap") return Promise.resolve(baseCap);
      if (path === "/settings") return Promise.resolve(baseSettings);
      return Promise.resolve({});
    });
    const user = userEvent.setup();
    mount();

    await user.click(await screen.findByRole("button", { name: "ai.preview" }));
    const on = screen.getByRole("checkbox", { name: /ai\.feature\.probable_cause/ });
    await user.click(on);
    expect(on).toBeChecked();

    await user.click(screen.getByRole("checkbox", { name: /ai\.raw_metrics/ }));
    expect(on).not.toBeChecked();
    expect(screen.queryByRole("region", { name: "ai.preview_of" })).toBeNull();
  });
});
