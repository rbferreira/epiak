// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const postMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  post: (...a: unknown[]) => postMock(...a),
}));

import { AgentUninstall } from "./AgentUninstall";

afterEach(() => {
  cleanup();
  postMock.mockReset();
});

describe("AgentUninstall", () => {
  it("does not show the failure of an earlier try when the dialog is opened again", async () => {
    postMock.mockRejectedValue(new Error("the agent did not answer"));
    render(
      <QueryClientProvider client={new QueryClient()}>
        <AgentUninstall host="web1" agent={{ connected: true, can_uninstall: true }} />
      </QueryClientProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "agentremove.button" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "agentremove.uninstall" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("the agent did not answer");
    fireEvent.click(within(dialog).getByRole("button", { name: "common.cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "agentremove.button" }));
    expect(within(await screen.findByRole("dialog")).queryByRole("alert")).toBeNull();
  });
});
