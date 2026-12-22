// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const getTextMock = vi.fn();
const uploadMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  getText: (...a: unknown[]) => getTextMock(...a),
  upload: (...a: unknown[]) => uploadMock(...a),
}));

import YamlConfig from "./YamlConfig";

afterEach(cleanup);

beforeEach(() => {
  getTextMock.mockReset();
  uploadMock.mockReset();
  getTextMock.mockResolvedValue("hosts:\n  - name: web1\n");
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/settings/yaml", element: <YamlConfig /> }], { initialEntries: ["/settings/yaml"] });
  return render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("YamlConfig Apply double submit", () => {
  it("disables Apply and only sends one apply request while busy", async () => {
    let finishApply!: () => void;
    uploadMock.mockImplementation((path: string) => {
      if (path.startsWith("/config/import/preview")) {
        return Promise.resolve({
          added: [{ kind: "host", name: "web1" }],
          changed: null,
          removed: null,
          missing_secrets: null,
          diff_hash: "abc123",
        });
      }
      return new Promise<void>((resolve) => {
        finishApply = resolve;
      });
    });

    const user = userEvent.setup();
    mount();

    const previewBtn = await screen.findByRole("button", { name: "config.yaml_preview" });
    await waitFor(() => expect(previewBtn).toBeEnabled());
    await user.click(previewBtn);

    const applyBtn = await screen.findByRole("button", { name: "config.apply" });
    fireEvent.click(applyBtn);
    fireEvent.click(applyBtn);

    await waitFor(() => expect(applyBtn).toBeDisabled());
    expect(applyBtn).toHaveAttribute("aria-busy", "true");
    const applyCalls = uploadMock.mock.calls.filter(([p]) => typeof p === "string" && p.startsWith("/config/import/apply"));
    expect(applyCalls).toHaveLength(1);

    finishApply();
    await waitFor(() => expect(screen.getByText("config.applied")).toBeInTheDocument());
  });
});

describe("YamlConfig unsaved edits", () => {
  it("asks before Reload throws the edited text away", async () => {
    const user = userEvent.setup();
    mount();
    const text = await screen.findByRole("textbox");
    await waitFor(() => expect(text).toBeEnabled());
    await user.type(text, "x");
    await user.click(screen.getByRole("button", { name: "config.yaml_reload" }));
    expect(screen.getByText("config.yaml_reload_title")).toBeInTheDocument();
    expect(getTextMock).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole("button", { name: "config.yaml_reload_confirm" }));
    await waitFor(() => expect(getTextMock).toHaveBeenCalledTimes(2));
  });

  it("reloads at once when nothing was edited", async () => {
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(screen.getByRole("textbox")).toBeEnabled());
    await user.click(screen.getByRole("button", { name: "config.yaml_reload" }));
    expect(screen.queryByText("config.yaml_reload_title")).toBeNull();
    await waitFor(() => expect(getTextMock).toHaveBeenCalledTimes(2));
  });
});
