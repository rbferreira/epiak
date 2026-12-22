// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));

import { KnowledgeSection } from "./KnowledgeSection";

afterEach(() => {
  cleanup();
  getMock.mockReset();
});

const show = () =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter>
        <KnowledgeSection object="host:web1" offered={["host:web1"]} />
      </MemoryRouter>
    </QueryClientProvider>,
  );

describe("What we know", () => {
  it("says it could not load, and not that nothing is recorded, when the read fails", async () => {
    getMock.mockRejectedValue(new Error("down"));
    show();
    expect(await screen.findByText("common.load_failed")).toBeInTheDocument();
    expect(screen.queryByText("knowledge.none")).toBeNull();
  });

  it("says nothing is recorded when the read answers with no entries", async () => {
    getMock.mockImplementation((path: string) => (path.startsWith("/knowledge/retrieve") ? Promise.resolve({ entries: [], last_time: [], draft: null }) : Promise.reject(new Error("x"))));
    show();
    expect(await screen.findByText("knowledge.none")).toBeInTheDocument();
  });

  it("moves the focus into the form Add opens, and back to Add when it closes", async () => {
    getMock.mockImplementation((path: string) => {
      if (path.startsWith("/knowledge/retrieve")) return Promise.resolve({ entries: [], last_time: [], draft: null });
      if (path === "/me") return Promise.resolve({ username: "u", role: "operator", kind: "user" });
      return Promise.reject(new Error("x"));
    });
    show();
    fireEvent.click(await screen.findByRole("button", { name: "knowledge.add" }));
    expect(screen.getByLabelText("knowledge.form.type")).toHaveFocus();
    fireEvent.click(screen.getByRole("button", { name: "common.cancel" }));
    expect(screen.getByRole("button", { name: "knowledge.add" })).toHaveFocus();
  });
});
