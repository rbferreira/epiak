// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../api/client";
import { initI18n } from "../../i18n";

const getMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));

import Audit from "./Audit";

beforeAll(() => initI18n("en"));
afterEach(cleanup);

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/settings/audit", element: <Audit /> }], { initialEntries: ["/settings/audit"] });
  return render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

const entry = (id: number) => ({ id, at: "2026-12-21T10:00:00Z", actor_kind: "user", actor_name: "alex", action: "host.update", object: "host:web1" });

describe("Settings › Audit", () => {
  it("says the log could not be read instead of showing an empty table", async () => {
    getMock.mockRejectedValue(new ApiError(500, "internal", "boom"));
    mount();
    expect(await screen.findByRole("alert")).toHaveTextContent("This could not be loaded");
  });

  it("keeps the rows on screen while Show more fetches", async () => {
    let more!: (v: unknown) => void;
    getMock.mockImplementation((path: string) => {
      if (path.includes("counts")) return Promise.resolve({ people: 100, epiak: 0, sign_ins: 0, failed_sign_ins: 0, all: 100 });
      if (path.includes("limit=200")) return new Promise((resolve) => (more = resolve));
      return Promise.resolve(Array.from({ length: 100 }, (_, i) => entry(i + 1)));
    });
    const user = userEvent.setup();
    mount();
    await user.click(await screen.findByRole("button", { name: "Show more" }));
    await waitFor(() => expect(more).toBeDefined());
    expect(screen.getAllByRole("row").length).toBeGreaterThan(100);
    more([]);
  });
});
