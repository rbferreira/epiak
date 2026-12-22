// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const getMock = vi.hoisted(() => vi.fn());
const postMock = vi.hoisted(() => vi.fn());
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: getMock,
  post: postMock,
}));

import Knowledge from "./Knowledge";

const draft = {
  id: 7,
  type: "note",
  title: "Why web1 restarts",
  body: "",
  fields: {},
  subjects: [],
  incidents: [],
  status: "draft",
  origin: "ai",
  created_by: "epibot",
  created_at: "2026-12-20T10:00:00Z",
  confirmed_by: null,
  confirmed_at: null,
  updated_by: null,
  updated_at: "2026-12-20T10:00:00Z",
  version: 1,
  expired: false,
};

beforeEach(() => {
  getMock.mockImplementation(async (path: string) => {
    if (path === "/me") return { id: 1, username: "ana", role: "operator", kind: "user", must_change_password: false, disabled: false, version: 1, csrf_token: "x" };
    if (path === "/knowledge/summary") return { drafts: 1, confirmed: 0, archived: 0 };
    if (path.startsWith("/knowledge?")) return { entries: [draft], total: 1 };
    return {};
  });
});

afterEach(() => {
  cleanup();
  getMock.mockReset();
  postMock.mockReset();
});

function show(initial = "/knowledge?view=drafts") {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/knowledge", element: <Knowledge /> }], { initialEntries: [initial] });
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("Knowledge discarding drafts", () => {
  it("says how many drafts the server left alone, never closing the dialog in silence", async () => {
    const user = userEvent.setup();
    postMock.mockResolvedValue({ discarded: [], skipped: [{ id: 7, reason: "not_draft" }] });
    show();
    await user.click(await screen.findByLabelText("knowledge.select_all"));
    await user.click(screen.getByRole("button", { name: "knowledge.discard_many" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "knowledge.discard_many" }));
    expect(await screen.findByText("knowledge.discard_skipped")).toBeInTheDocument();
  });
});

describe("Knowledge search", () => {
  it("keeps the focus in the field after Enter, so the keyboard user does not start again from the top", async () => {
    const user = userEvent.setup();
    show();
    const field = await screen.findByRole("searchbox");
    await user.type(field, "disk{Enter}");
    await waitFor(() => expect(getMock.mock.calls.some((c) => String(c[0]).includes("q=disk"))).toBe(true));
    expect(screen.getByRole("searchbox")).toBe(field);
    expect(document.activeElement).toBe(field);
  });
});
