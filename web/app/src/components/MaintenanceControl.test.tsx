// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { forgetServerDate, noteServerDate } from "../api/clock";

const getMock = vi.fn();
const postMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  post: (...a: unknown[]) => postMock(...a),
}));

import { MaintenanceControl } from "./MaintenanceControl";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  forgetServerDate();
  getMock.mockImplementation((path: string) =>
    Promise.resolve(path === "/me" ? { username: "u", role: "operator", kind: "user" } : []),
  );
  postMock.mockResolvedValue({});
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  forgetServerDate();
  getMock.mockReset();
  postMock.mockReset();
});

describe("Put in maintenance", () => {
  it("stamps the window with the server's clock, not the browser's", async () => {
    const browser = Date.parse("2026-12-21T10:00:00Z");
    vi.setSystemTime(browser);
    noteServerDate("Mon, 21 Dec 2026 10:08:00 GMT", browser); // the browser is 8 min behind
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MaintenanceControl object="host:web1" name="web1" state="up" />
      </QueryClientProvider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: "maintenance.put" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "maintenance.put" }));
    await vi.waitFor(() => expect(postMock).toHaveBeenCalled());
    const body = postMock.mock.calls[0]?.[1] as { starts_at: string; ends_at: string };
    expect(body.starts_at).toBe("2026-12-21T10:08:00.000Z");
    expect(body.ends_at).toBe("2026-12-21T11:08:00.000Z");
  });
});
