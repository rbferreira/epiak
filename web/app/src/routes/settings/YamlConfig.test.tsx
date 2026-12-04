// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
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
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={["/settings/yaml"]}>
        <YamlConfig />
      </MemoryRouter>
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
