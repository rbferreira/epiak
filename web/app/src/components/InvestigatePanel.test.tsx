// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Investigations, Session } from "./investigateModel";

const getMock = vi.fn();
const postMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  post: (...a: unknown[]) => postMock(...a),
}));

import { InvestigatePanel } from "./InvestigatePanel";

afterEach(() => {
  cleanup();
  getMock.mockReset();
  postMock.mockReset();
});

const session = (over: Partial<Session> = {}): Session => ({
  id: 1,
  incident_id: 3,
  host: "web1",
  mode: "diagnose",
  trigger: "alex",
  state: "done",
  finding: { problem: "The disk is full.", fix: "Rotate the logs." },
  tokens_in: 0,
  tokens_out: 0,
  started_at: "2026-12-01T10:00:00Z",
  steps: [],
  proposal: null,
  outputs: true,
  ...over,
});

const show = (list: () => Promise<Investigations>) => {
  getMock.mockImplementation((path: string) => (path === "/agent" ? Promise.resolve({ on: true }) : list()));
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <InvestigatePanel incident={3} operator resolved={false} />
    </QueryClientProvider>,
  );
};

describe("the investigation panel", () => {
  it("says the sessions could not be read, rather than drawing nothing", async () => {
    show(() => Promise.reject(new Error("down")));
    expect(await screen.findByRole("alert")).toHaveTextContent("common.load_failed");
  });

  it("keeps the line of a session a status when it has ended, so its end is announced", async () => {
    show(() => Promise.resolve({ sessions: [session()], available: true, mode: "diagnose" }));
    expect((await screen.findAllByRole("status")).length).toBeGreaterThan(0);
  });

  it("announces a rating that could not be kept", async () => {
    postMock.mockRejectedValue(new Error("not kept"));
    show(() => Promise.resolve({ sessions: [session()], available: true, mode: "diagnose" }));
    fireEvent.click(await screen.findByRole("button", { name: "investigate.rate_up" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("not kept");
  });
});
