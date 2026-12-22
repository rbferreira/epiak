// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../api/client";

const getMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));

import { ContainersView } from "./Containers";

const boom = () => Promise.reject(new ApiError(500, "internal", "boom"));
const counts = { attention: 0, running: 1, stopped: 0, all: 1, omitted: 0 };

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

beforeEach(() => {
  getMock.mockReset();
  vi.stubGlobal("fetch", vi.fn(() => Promise.resolve({ ok: true, json: () => Promise.resolve({ status: "success", data: { result: [] } }) } as Response)));
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={["/hosts?view=containers"]}>
        <ContainersView switcher={null} />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("Containers when requests fail", () => {
  it("says it could not load a list that failed, never that no container needs anyone", async () => {
    getMock.mockImplementation((path: string) => {
      if (path.startsWith("/containers/counts")) return Promise.resolve(counts);
      if (path.startsWith("/containers?")) return boom();
      return Promise.resolve({ counts: {}, incidents: [], objects: [] });
    });
    mount();
    expect(await screen.findByText("common.load_failed")).toBeInTheDocument();
    expect(screen.queryByText("containers.empty_all")).toBeNull();
    expect(screen.queryByText("containers.empty_attention")).toBeNull();
  });

  it("opens on all when the counts failed, instead of waiting for them for good", async () => {
    getMock.mockImplementation((path: string) => {
      if (path.startsWith("/containers/counts")) return boom();
      if (path.startsWith("/containers?view=all")) return Promise.resolve([]);
      return Promise.resolve({ counts: {}, incidents: [], objects: [] });
    });
    mount();
    expect(await screen.findByText("containers.empty_all")).toBeInTheDocument();
  });
});
