// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));

import { DiscoveryExclusions } from "./DiscoveryExclusions";

const entry = (version: number, note = "a printer") => ({
  id: 4,
  entry: "192.0.2.7",
  kind: "address",
  note,
  addresses: 1,
  covers: [],
  created_by: "admin",
  created_at: "2026-12-03T10:00:00Z",
  version,
});

afterEach(() => cleanup());
beforeEach(() => {
  getMock.mockReset();
  getMock.mockResolvedValue({ exclusions: [entry(1)], max: 256 });
});

describe("DiscoveryExclusions", () => {
  it("keeps what is being typed in an open edit when the list is read again after someone else's change", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const router = createMemoryRouter([{ path: "/", element: <DiscoveryExclusions /> }]);
    render(
      <QueryClientProvider client={qc}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "checkform.edit" }));
    const note = await screen.findByLabelText("discovery.field_note");
    await user.clear(note);
    await user.type(note, "my words");

    getMock.mockResolvedValue({ exclusions: [entry(2, "someone else's words")], max: 256 });
    await act(async () => {
      await qc.invalidateQueries({ queryKey: ["discovery-exclusions"] });
    });
    await waitFor(() => expect(getMock.mock.calls.length).toBeGreaterThan(1));
    expect(screen.getByLabelText("discovery.field_note")).toHaveValue("my words");
  });
});
