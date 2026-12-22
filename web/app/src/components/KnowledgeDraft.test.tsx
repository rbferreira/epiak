// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Entry } from "../api/knowledge";

const postMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  post: (...a: unknown[]) => postMock(...a),
}));

import { Draft } from "./KnowledgeSection";

const draft = (version: number): Entry => ({
  id: 7,
  type: "resolution",
  title: "Disk full on web1",
  body: "",
  fields: { symptom: "writes fail", fix: "rotated the logs" },
  subjects: ["host:web1"],
  incidents: [3],
  status: "draft",
  origin: "mechanical",
  created_by: "epiak",
  created_at: "2026-12-01T10:00:00Z",
  confirmed_by: null,
  confirmed_at: null,
  updated_by: null,
  updated_at: "2026-12-01T10:00:00Z",
  version,
  expired: false,
});

afterEach(() => {
  cleanup();
  postMock.mockReset();
});

describe("the draft of an incident", () => {
  it("confirms against the version its form was filled from, not a newer one it never showed", async () => {
    postMock.mockResolvedValue({});
    const qc = new QueryClient();
    const ui = (version: number) => (
      <QueryClientProvider client={qc}>
        <Draft draft={draft(version)} operator offered={["host:web1"]} onDone={() => undefined} />
      </QueryClientProvider>
    );
    const { rerender } = render(ui(3));
    rerender(ui(4)); // another tab saved the draft: the live update brings version 4, the form still shows 3
    fireEvent.click(screen.getByRole("button", { name: "knowledge.confirm" }));
    await waitFor(() => expect(postMock).toHaveBeenCalled());
    expect(postMock.mock.calls[0]?.[0]).toBe("/knowledge/7/confirm");
    expect(postMock.mock.calls[0]?.[2]).toEqual({ ifMatch: 3 });
  });
});
