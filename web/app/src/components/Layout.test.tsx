// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));

import { UserMenu } from "./Layout";

afterEach(() => {
  cleanup();
  getMock.mockReset();
});

const show = () =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <UserMenu />
    </QueryClientProvider>,
  );

describe("the user menu", () => {
  it("has a name while the user is still being read", () => {
    getMock.mockReturnValue(new Promise(() => undefined));
    show();
    expect(screen.getByRole("button", { name: "nav.account_menu" })).toBeInTheDocument();
  });

  it("is named by the user once known", async () => {
    getMock.mockResolvedValue({ username: "alex", role: "admin", kind: "user" });
    show();
    expect(await screen.findByRole("button", { name: "alex" })).toBeInTheDocument();
  });
});
