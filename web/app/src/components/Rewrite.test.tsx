// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Entry } from "../api/knowledge";

const postMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  post: (...a: unknown[]) => postMock(...a),
}));

import { Rewrite } from "./Rewrite";

afterEach(() => {
  cleanup();
  postMock.mockReset();
});

const entry = { id: 7, type: "note", title: "Disk full", body: "", fields: {}, subjects: [], incidents: [], status: "draft", version: 2 } as unknown as Entry;

describe("Rewrite with AI", () => {
  it("moves the focus to Accept when the proposal comes, back to Ask when it is discarded, and busies Accept while it runs", async () => {
    postMock.mockResolvedValueOnce({ rewrite: "r", model: "m", title: "Disk full on web1", body: "", fields: {} });
    render(
      <QueryClientProvider client={new QueryClient()}>
        <Rewrite entry={entry} />
      </QueryClientProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "rewrite.ask" }));
    const accept = await screen.findByRole("button", { name: "rewrite.accept" });
    expect(accept).toHaveFocus();
    postMock.mockReturnValue(new Promise(() => undefined));
    fireEvent.click(accept);
    await vi.waitFor(() => expect(accept).toHaveAttribute("aria-busy", "true"));
    expect(screen.getByRole("button", { name: "rewrite.discard" })).toBeDisabled();
  });

  it("gives the focus back to Ask when the proposal is discarded", async () => {
    postMock.mockResolvedValueOnce({ rewrite: "r", model: "m", title: "t", body: "", fields: {} });
    render(
      <QueryClientProvider client={new QueryClient()}>
        <Rewrite entry={entry} />
      </QueryClientProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "rewrite.ask" }));
    fireEvent.click(await screen.findByRole("button", { name: "rewrite.discard" }));
    expect(screen.getByRole("button", { name: "rewrite.ask" })).toHaveFocus();
  });
});
