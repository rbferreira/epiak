// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
const delMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  del: (...a: unknown[]) => delMock(...a),
}));

import { Sessions } from "./Sessions";

afterEach(() => {
  cleanup();
  getMock.mockReset();
});

const show = () =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <Sessions />
    </QueryClientProvider>,
  );

describe("the list of sessions", () => {
  it("says it is loading while the list is on its way", () => {
    getMock.mockReturnValue(new Promise(() => undefined));
    show();
    expect(screen.getByRole("status")).toHaveTextContent("common.loading");
  });

  it("says it could not load when the list fails, and not that there are none", async () => {
    getMock.mockRejectedValue(new Error("down"));
    show();
    expect(await screen.findByRole("alert")).toHaveTextContent("common.load_failed");
    expect(screen.queryByText("sessions.none")).toBeNull();
  });

  it("keeps the focus on the list when the session it ended is gone", async () => {
    const one = { id: "a", created_at: "2026-12-01T10:00:00Z", last_seen_at: "2026-12-01T10:00:00Z", source: "192.0.2.1", user_agent: "", second_factor: "", current: true };
    const two = { ...one, id: "b", current: false };
    let rows = [one, two];
    getMock.mockImplementation(() => Promise.resolve(rows));
    delMock.mockImplementation(() => {
      rows = [one];
      return Promise.resolve();
    });
    show();
    fireEvent.click((await screen.findAllByRole("button", { name: "sessions.end" }))[0] as HTMLElement);
    await vi.waitFor(() => expect(screen.getByRole("table")).toHaveFocus());
  });
});
