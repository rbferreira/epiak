// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../api/client";

const postMock = vi.hoisted(() => vi.fn());
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: async () => [],
  post: postMock,
}));

import NewHost from "./NewHost";

afterEach(() => {
  cleanup();
  postMock.mockReset();
});

describe("NewHost when the step after the host fails", () => {
  it("keeps the host as added and retries only that step, never the host", async () => {
    const user = userEvent.setup();
    postMock.mockImplementation(async (path: string) => {
      if (path === "/hosts") return {};
      if (postMock.mock.calls.filter((c) => c[0] === path).length === 1) throw new ApiError(400, "agent_address_missing", "no agent address");
      return { command: "curl example.com | sh" };
    });
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <NewHost />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    await user.type(screen.getByLabelText("newhost.name"), "web1");
    await user.type(screen.getByLabelText("newhost.address"), "192.0.2.10");
    await user.click(screen.getByRole("radio", { name: /newhost\.how_agent(?!_)/ }));
    await user.click(screen.getByRole("button", { name: "newhost.submit" }));

    expect(await screen.findByText("newhost.second_failed")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "newhost.retry" }));
    expect(await screen.findByText("curl example.com | sh")).toBeInTheDocument();
    expect(postMock.mock.calls.filter((c) => c[0] === "/hosts")).toHaveLength(1);
    expect(postMock.mock.calls.filter((c) => c[0] === "/hosts/web1/agent/install")).toHaveLength(2);
  });
});
