// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

let ask: (() => Promise<boolean>) | null = null;
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: () => Promise.resolve({ username: "u", role: "admin", kind: "user" }),
  onReauthRequired: (fn: (() => Promise<boolean>) | null) => {
    ask = fn;
  },
}));

import { Reauth } from "./Reauth";

afterEach(() => {
  cleanup();
  ask = null;
});

describe("Reauth", () => {
  it("lets go of a request that is waiting when it goes away", async () => {
    const { unmount } = render(
      <QueryClientProvider client={new QueryClient()}>
        <Reauth />
      </QueryClientProvider>,
    );
    const waiting = ask?.();
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    unmount();
    await expect(waiting).resolves.toBe(false);
    expect(ask).toBeNull();
  });
});
