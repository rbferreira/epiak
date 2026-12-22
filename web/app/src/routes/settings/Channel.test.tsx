// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
const patchMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  patch: (...a: unknown[]) => patchMock(...a),
}));

import Channel from "./Channel";

afterEach(cleanup);

const hook = { id: 5, name: "hook", kind: "webhook", language: "en", url: "https://hooks.example.com/x", has_secret: true, templates: {}, enabled: true, version: 3, quiet_hours: null };

beforeEach(() => {
  getMock.mockReset();
  patchMock.mockReset();
  getMock.mockImplementation((path: string) => Promise.resolve(path === "/channels/5" ? hook : { events: [] }));
  patchMock.mockResolvedValue({ ...hook, version: 4, secret_once: "s3cret" });
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/settings/channels/:id", element: <Channel /> }], { initialEntries: ["/settings/channels/5"] });
  return render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("Channel › new signing secret", () => {
  it("asks first, saying the old secret stops working, and only then changes it", async () => {
    const user = userEvent.setup();
    mount();
    await user.click(await screen.findByRole("button", { name: "channels.regenerate" }));
    const dialog = screen.getByRole("dialog");
    expect(dialog).toHaveTextContent("channels.regenerate_stops");
    expect(patchMock).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "channels.regenerate" }));
    await waitFor(() => expect(patchMock).toHaveBeenCalledWith("/channels/5", { regenerate_secret: true }, { ifMatch: 3 }));
  });
});
